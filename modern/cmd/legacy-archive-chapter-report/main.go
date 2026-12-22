package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	_ "modernc.org/sqlite"
)

type sourceIdentity struct {
	connector string
	mangaID   string
}

type chapterRecord struct {
	id, title, language string
}

type archiveRecord struct {
	path, connector, mangaID, title, status string
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type sample struct {
	Path      string `json:"path"`
	Title     string `json:"title,omitempty"`
	Chapter   string `json:"chapter,omitempty"`
	Status    string `json:"status"`
	MatchMode string `json:"matchMode,omitempty"`
}

type report struct {
	Database                  string         `json:"database"`
	AuditManifest             string         `json:"auditManifest"`
	SourceRoot                string         `json:"sourceRoot"`
	Archives                  int            `json:"archives"`
	ByStatus                  map[string]int `json:"byStatus"`
	ExactTitle                int            `json:"exactTitleMatches"`
	OrdinalMatch              int            `json:"conservativeOrdinalMatches"`
	Unmatched                 int            `json:"noCurrentChapterRecord"`
	Ambiguous                 int            `json:"ambiguousChapterMatch"`
	AlreadyTracked            int            `json:"alreadyRecordedAsDownloaded"`
	KnownChapterNoDownloadRow int            `json:"knownChapterWithoutDownloadRow"`
	Samples                   []sample       `json:"samples,omitempty"`
	ElapsedMS                 int64          `json:"elapsedMs"`
}

func main() {
	database := flag.String("database", "", "read-only HakuNeko library SQLite database")
	auditManifest := flag.String("audit-manifest", "", "read-only legacy archive audit manifest")
	flag.Parse()

	started := time.Now()
	result, err := buildReport(context.Background(), *database, *auditManifest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	result.ElapsedMS = time.Since(started).Milliseconds()
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func buildReport(ctx context.Context, databasePath, auditPath string) (report, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(auditPath) == "" {
		return report{}, errors.New("database and audit-manifest are required")
	}
	databasePath, err := filepath.Abs(databasePath)
	if err != nil {
		return report{}, fmt.Errorf("resolve database path: %w", err)
	}
	auditPath, err = filepath.Abs(auditPath)
	if err != nil {
		return report{}, fmt.Errorf("resolve audit manifest path: %w", err)
	}
	if databasePath == auditPath {
		return report{}, errors.New("audit manifest must not be the live library database")
	}
	db, err := openReadOnly(databasePath)
	if err != nil {
		return report{}, fmt.Errorf("open library database read-only: %w", err)
	}
	defer db.Close()
	manifest, err := openReadOnly(auditPath)
	if err != nil {
		return report{}, fmt.Errorf("open archive audit manifest read-only: %w", err)
	}
	defer manifest.Close()

	var sourceRoot string
	if err := manifest.QueryRowContext(ctx, `SELECT source_root FROM audit_meta WHERE id=1`).Scan(&sourceRoot); err != nil {
		return report{}, fmt.Errorf("read audit manifest metadata: %w", err)
	}
	archives, err := loadArchives(ctx, manifest)
	if err != nil {
		return report{}, err
	}
	snapshot, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return report{}, fmt.Errorf("begin read-only library snapshot: %w", err)
	}
	defer snapshot.Rollback()
	chapters, byNumber, err := loadChapterIndex(ctx, snapshot)
	if err != nil {
		return report{}, err
	}
	downloads, err := loadDownloadedIndex(ctx, snapshot)
	if err != nil {
		return report{}, err
	}
	if err := snapshot.Commit(); err != nil {
		return report{}, fmt.Errorf("finish read-only library snapshot: %w", err)
	}

	result := report{
		Database: databasePath, AuditManifest: auditPath, SourceRoot: sourceRoot,
		Archives: len(archives), ByStatus: make(map[string]int), Samples: make([]sample, 0, 30),
	}
	sampleCounts := make(map[string]int)
	for _, archive := range archives {
		if archive.status != "matched" || archive.connector == "" || archive.mangaID == "" {
			status := "title-" + archive.status
			result.ByStatus[status]++
			addSample(&result, sampleCounts, sample{Path: archive.path, Title: archive.title, Status: status})
			continue
		}
		label := strings.TrimSuffix(filepath.Base(archive.path), filepath.Ext(archive.path))
		identity := sourceIdentity{connector: archive.connector, mangaID: archive.mangaID}
		candidates := exactChapterCandidates(chapters, identity, label)
		matchMode := "exact-title"
		if len(candidates) == 0 {
			candidates = ordinalChapterCandidates(byNumber, identity, label)
			matchMode = "chapter-ordinal"
		}
		if language := archiveLanguage(label); language != "" {
			candidates = candidatesForLanguage(candidates, language)
		}
		if len(candidates) == 0 {
			result.Unmatched++
			result.ByStatus["no-chapter-record"]++
			addSample(&result, sampleCounts, sample{Path: archive.path, Title: archive.title, Chapter: label, Status: "no-chapter-record"})
			continue
		}
		candidates = uniqueChapterRecords(candidates)
		if len(candidates) != 1 {
			result.Ambiguous++
			result.ByStatus["ambiguous-chapter-match"]++
			addSample(&result, sampleCounts, sample{Path: archive.path, Title: archive.title, Chapter: label, Status: "ambiguous-chapter-match", MatchMode: matchMode})
			continue
		}
		chapter := candidates[0]
		if matchMode == "exact-title" {
			result.ExactTitle++
		} else {
			result.OrdinalMatch++
		}
		key := domain.ChapterTitleKey(chapter.title, effectiveChapterLanguage(identity.connector, chapter.language))
		if _, ok := downloads[identity][key]; ok {
			result.AlreadyTracked++
			result.ByStatus["already-recorded-download"]++
			addSample(&result, sampleCounts, sample{Path: archive.path, Title: archive.title, Chapter: chapter.title, Status: "already-recorded-download", MatchMode: matchMode})
			continue
		}
		result.KnownChapterNoDownloadRow++
		result.ByStatus["known-chapter-without-download-row"]++
		addSample(&result, sampleCounts, sample{Path: archive.path, Title: archive.title, Chapter: chapter.title, Status: "known-chapter-without-download-row", MatchMode: matchMode})
	}
	return result, nil
}

func loadArchives(ctx context.Context, manifest *sql.DB) ([]archiveRecord, error) {
	rows, err := manifest.QueryContext(ctx, `SELECT source_path,connector,manga_id,title,status FROM archives ORDER BY source_path`)
	if err != nil {
		return nil, fmt.Errorf("read audited archives: %w", err)
	}
	defer rows.Close()
	var result []archiveRecord
	for rows.Next() {
		var item archiveRecord
		if err := rows.Scan(&item.path, &item.connector, &item.mangaID, &item.title, &item.status); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func loadChapterIndex(ctx context.Context, db queryer) (map[sourceIdentity]map[string][]chapterRecord, map[sourceIdentity]map[string][]chapterRecord, error) {
	byTitle := make(map[sourceIdentity]map[string][]chapterRecord)
	byNumber := make(map[sourceIdentity]map[string][]chapterRecord)
	rows, err := db.QueryContext(ctx, `SELECT connector,manga_id,chapter_id,title,language FROM chapters
UNION
SELECT connector,manga_id,chapter_id,title,language FROM chapter_cache
ORDER BY connector,manga_id,chapter_id,language`)
	if err != nil {
		return nil, nil, fmt.Errorf("read cached chapter records: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var identity sourceIdentity
		var item chapterRecord
		if err := rows.Scan(&identity.connector, &identity.mangaID, &item.id, &item.title, &item.language); err != nil {
			return nil, nil, err
		}
		normalized := domain.NormalizeChapterTitle(item.title)
		if normalized == "" {
			continue
		}
		if byTitle[identity] == nil {
			byTitle[identity] = make(map[string][]chapterRecord)
		}
		byTitle[identity][normalized] = append(byTitle[identity][normalized], item)
		if number := domain.CanonicalChapterNumber(item.title); number != "" {
			if byNumber[identity] == nil {
				byNumber[identity] = make(map[string][]chapterRecord)
			}
			byNumber[identity][number] = append(byNumber[identity][number], item)
		}
	}
	return byTitle, byNumber, rows.Err()
}

func loadDownloadedIndex(ctx context.Context, db queryer) (map[sourceIdentity]map[string]struct{}, error) {
	result := make(map[sourceIdentity]map[string]struct{})
	rows, err := db.QueryContext(ctx, `SELECT connector,manga_id,title_key FROM downloaded_chapters ORDER BY connector,manga_id,title_key`)
	if err != nil {
		return nil, fmt.Errorf("read recorded downloaded chapters: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var identity sourceIdentity
		var key string
		if err := rows.Scan(&identity.connector, &identity.mangaID, &key); err != nil {
			return nil, err
		}
		if result[identity] == nil {
			result[identity] = make(map[string]struct{})
		}
		result[identity][key] = struct{}{}
	}
	return result, rows.Err()
}

func exactChapterCandidates(index map[sourceIdentity]map[string][]chapterRecord, identity sourceIdentity, label string) []chapterRecord {
	return index[identity][domain.NormalizeChapterTitle(label)]
}

func ordinalChapterCandidates(index map[sourceIdentity]map[string][]chapterRecord, identity sourceIdentity, label string) []chapterRecord {
	number := domain.CanonicalChapterNumber(label)
	if number == "" {
		return nil
	}
	var result []chapterRecord
	for _, candidate := range index[identity][number] {
		if domain.SameCanonicalChapterTitle(label, candidate.title) {
			result = append(result, candidate)
		}
	}
	return result
}

func uniqueChapterRecords(items []chapterRecord) []chapterRecord {
	seen := make(map[string]struct{}, len(items))
	result := make([]chapterRecord, 0, len(items))
	for _, item := range items {
		key := item.id + "\x00" + item.language
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, item)
	}
	return result
}

func archiveLanguage(label string) string {
	lower := strings.ToLower(label)
	if strings.Contains(lower, "(id)") || strings.Contains(lower, "(indonesian)") {
		return "id"
	}
	if strings.Contains(lower, "(en)") || strings.Contains(lower, "(english)") {
		return "en"
	}
	return ""
}

func candidatesForLanguage(items []chapterRecord, language string) []chapterRecord {
	result := make([]chapterRecord, 0, len(items))
	for _, item := range items {
		if strings.EqualFold(item.language, language) {
			result = append(result, item)
		}
	}
	return result
}

func effectiveChapterLanguage(connector, language string) string {
	if strings.TrimSpace(language) == "" && connector != "mangadex" {
		return "en"
	}
	return language
}

func addSample(result *report, counts map[string]int, item sample) {
	if len(result.Samples) < 30 && counts[item.Status] < 2 {
		result.Samples = append(result.Samples, item)
		counts[item.Status]++
	}
}

func openReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String() + "?mode=ro"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
