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
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	_ "modernc.org/sqlite"
)

type source struct {
	titleID, title, connector, connectorName, mangaID string
	primaryConnector, primaryMangaID                  string
}

func (s source) primary() bool {
	return s.connector == s.primaryConnector && s.mangaID == s.primaryMangaID
}

type archive struct {
	TitleID       string `json:"titleId"`
	Title         string `json:"title"`
	Connector     string `json:"connector"`
	ConnectorName string `json:"connectorName"`
	MangaID       string `json:"mangaId"`
	ChapterTitle  string `json:"chapterTitle"`
	TitleKey      string `json:"titleKey"`
	Language      string `json:"language"`
	Path          string `json:"path"`
	Bytes         int64  `json:"bytes"`
	RecordedPages int    `json:"recordedPages"`
	PageCount     int    `json:"pageCount"`
	PageDigest    string `json:"pageSequenceSha256,omitempty"`
	Primary       bool   `json:"primary"`
}

type pair struct {
	TitleID          string  `json:"titleId"`
	Title            string  `json:"title"`
	ChapterIdentity  string  `json:"chapterIdentity"`
	Left             archive `json:"left"`
	Right            archive `json:"right"`
	SamePageSequence bool    `json:"samePageSequence"`
	Reason           string  `json:"reason"`
}

type report struct {
	GeneratedAt          time.Time `json:"generatedAt"`
	Database             string    `json:"database"`
	DownloadRoot         string    `json:"downloadRoot"`
	CanonicalTitleID     string    `json:"canonicalTitleId,omitempty"`
	TrackedFiles         int       `json:"trackedFiles"`
	CandidatePairs       int       `json:"candidatePairs"`
	ExactPageSequence    int       `json:"exactPageSequencePairs"`
	DifferentPageContent int       `json:"differentPageContentPairs"`
	MissingFiles         int       `json:"missingFiles"`
	OutsideRoot          int       `json:"outsideDownloadRoot"`
	UnreadableArchives   int       `json:"unreadableArchives"`
	Pairs                []pair    `json:"pairs"`
}

func main() {
	databasePath := flag.String("database", "", "read-only library database")
	downloadRoot := flag.String("download-root", "", "canonical manga download root to audit")
	canonicalTitleID := flag.String("canonical-title-id", "", "optional canonical title ID to scope the archive scan")
	reportPath := flag.String("report", "", "new report path; existing files are never overwritten")
	planFromReport := flag.String("plan-from-report", "", "build a reviewed cleanup plan from an existing audit report")
	planPath := flag.String("plan", "", "new cleanup plan path, or the plan to apply")
	applyPlan := flag.Bool("apply-plan", false, "apply the exact cleanup plan and remove only verified duplicate files")
	verifyPlan := flag.Bool("verify-plan", false, "verify that a cleanup plan has been fully applied")
	flag.Parse()
	if *verifyPlan {
		if strings.TrimSpace(*databasePath) == "" || strings.TrimSpace(*downloadRoot) == "" || strings.TrimSpace(*planPath) == "" {
			fatal(errors.New("database, download-root, and plan are required to verify cleanup"))
		}
		result, err := verifyCleanupPlan(context.Background(), *databasePath, *downloadRoot, *planPath)
		if err != nil {
			fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fatal(err)
		}
		return
	}
	if *applyPlan {
		if strings.TrimSpace(*databasePath) == "" || strings.TrimSpace(*downloadRoot) == "" || strings.TrimSpace(*planPath) == "" {
			fatal(errors.New("database, download-root, and plan are required to apply a cleanup plan"))
		}
		result, err := applyCleanupPlan(context.Background(), *databasePath, *downloadRoot, *planPath)
		if err != nil {
			fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fatal(err)
		}
		return
	}
	if strings.TrimSpace(*planFromReport) != "" {
		if strings.TrimSpace(*databasePath) == "" || strings.TrimSpace(*downloadRoot) == "" || strings.TrimSpace(*planPath) == "" {
			fatal(errors.New("database, download-root, plan-from-report, and plan are required to build a cleanup plan"))
		}
		result, err := buildCleanupPlan(context.Background(), *databasePath, *downloadRoot, *planFromReport)
		if err != nil {
			fatal(err)
		}
		if err := writeJSONExclusive(*planPath, result); err != nil {
			fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result.Summary); err != nil {
			fatal(err)
		}
		return
	}
	if strings.TrimSpace(*databasePath) == "" || strings.TrimSpace(*downloadRoot) == "" || strings.TrimSpace(*reportPath) == "" {
		fatal(errors.New("database, download-root, and report are required"))
	}
	result, err := buildReportForTitle(context.Background(), *databasePath, *downloadRoot, strings.TrimSpace(*canonicalTitleID))
	if err != nil {
		fatal(err)
	}
	if err := writeReport(*reportPath, result); err != nil {
		fatal(err)
	}
	_ = json.NewEncoder(os.Stdout).Encode(struct {
		ReportPath string `json:"reportPath"`
		Tracked    int    `json:"trackedFiles"`
		Candidates int    `json:"candidatePairs"`
		Exact      int    `json:"exactPageSequencePairs"`
		Different  int    `json:"differentPageContentPairs"`
		Missing    int    `json:"missingFiles"`
		Outside    int    `json:"outsideDownloadRoot"`
		Unreadable int    `json:"unreadableArchives"`
	}{*reportPath, result.TrackedFiles, result.CandidatePairs, result.ExactPageSequence, result.DifferentPageContent, result.MissingFiles, result.OutsideRoot, result.UnreadableArchives})
}

func buildReport(ctx context.Context, databasePath, downloadRoot string) (report, error) {
	return buildReportForTitle(ctx, databasePath, downloadRoot, "")
}

func buildReportForTitle(ctx context.Context, databasePath, downloadRoot, canonicalTitleID string) (report, error) {
	databasePath, err := filepath.Abs(databasePath)
	if err != nil {
		return report{}, fmt.Errorf("resolve database path: %w", err)
	}
	downloadRoot, err = filepath.Abs(downloadRoot)
	if err != nil {
		return report{}, fmt.Errorf("resolve download root: %w", err)
	}
	rootInfo, err := os.Stat(downloadRoot)
	if err != nil {
		return report{}, fmt.Errorf("inspect download root: %w", err)
	}
	if !rootInfo.IsDir() {
		return report{}, errors.New("download root is not a directory")
	}
	db, err := openReadOnly(databasePath)
	if err != nil {
		return report{}, fmt.Errorf("open library read-only: %w", err)
	}
	defer db.Close()

	sources, err := loadSources(ctx, db, canonicalTitleID)
	if err != nil {
		return report{}, err
	}
	records, result, err := loadArchives(ctx, db, sources, downloadRoot, canonicalTitleID)
	if err != nil {
		return report{}, err
	}
	result.Database = databasePath
	result.DownloadRoot = downloadRoot
	result.CanonicalTitleID = canonicalTitleID
	result.TrackedFiles = len(records)

	groups := make(map[string][]archive)
	for _, record := range records {
		chapterTitle := canonicalAuditChapterTitle(record.Connector, record.ChapterTitle)
		identity := domain.CanonicalChapterNumber(chapterTitle)
		if identity == "" {
			identity = "title:" + domain.NormalizeChapterTitle(chapterTitle)
		} else {
			identity = "chapter:" + identity
		}
		key := record.TitleID + "\x00" + record.Language + "\x00" + identity
		groups[key] = append(groups[key], record)
	}
	digests := make(map[string]digestResult)
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		sort.Slice(group, func(i, j int) bool {
			if group[i].Connector != group[j].Connector {
				return group[i].Connector < group[j].Connector
			}
			if group[i].MangaID != group[j].MangaID {
				return group[i].MangaID < group[j].MangaID
			}
			return group[i].TitleKey < group[j].TitleKey
		})
		for i := 0; i < len(group); i++ {
			for j := i + 1; j < len(group); j++ {
				left, right := group[i], group[j]
				if left.Connector == right.Connector && left.MangaID == right.MangaID {
					continue
				}
				leftTitle := canonicalAuditChapterTitle(left.Connector, left.ChapterTitle)
				rightTitle := canonicalAuditChapterTitle(right.Connector, right.ChapterTitle)
				if !strings.EqualFold(left.Language, right.Language) || !domain.SameCanonicalChapterTitle(leftTitle, rightTitle) {
					continue
				}
				result.CandidatePairs++
				leftDigest := pageDigest(left.Path, digests)
				rightDigest := pageDigest(right.Path, digests)
				left.PageCount, left.PageDigest = leftDigest.count, leftDigest.digest
				right.PageCount, right.PageDigest = rightDigest.count, rightDigest.digest
				item := pair{TitleID: left.TitleID, Title: left.Title, ChapterIdentity: domain.CanonicalChapterNumber(left.ChapterTitle), Left: left, Right: right}
				switch {
				case leftDigest.err != "" || rightDigest.err != "":
					item.Reason = "one or both archives could not be read"
					result.UnreadableArchives++
				case leftDigest.count > 0 && leftDigest.count == rightDigest.count && leftDigest.digest == rightDigest.digest:
					item.SamePageSequence = true
					item.Reason = "exact same ordered page bytes; review as duplicate"
					result.ExactPageSequence++
				default:
					item.Reason = "page count or ordered page bytes differ; preserve both"
					result.DifferentPageContent++
				}
				result.Pairs = append(result.Pairs, item)
			}
		}
	}
	sort.Slice(result.Pairs, func(i, j int) bool {
		if result.Pairs[i].Title != result.Pairs[j].Title {
			return result.Pairs[i].Title < result.Pairs[j].Title
		}
		if result.Pairs[i].ChapterIdentity != result.Pairs[j].ChapterIdentity {
			return result.Pairs[i].ChapterIdentity < result.Pairs[j].ChapterIdentity
		}
		return result.Pairs[i].Left.Connector+result.Pairs[i].Right.Connector < result.Pairs[j].Left.Connector+result.Pairs[j].Right.Connector
	})
	result.GeneratedAt = time.Now().UTC()
	return result, nil
}

type digestResult struct {
	digest string
	count  int
	err    string
}

func pageDigest(path string, cache map[string]digestResult) digestResult {
	if result, ok := cache[path]; ok {
		return result
	}
	digest, count, err := domain.ArchivePageSequenceDigest(path)
	result := digestResult{digest: digest, count: count}
	if err != nil {
		result.err = err.Error()
	}
	cache[path] = result
	return result
}

func canonicalAuditChapterTitle(connector, title string) string {
	if !strings.EqualFold(strings.TrimSpace(connector), "mangadot") {
		return title
	}
	parts := strings.Fields(domain.NormalizeChapterTitle(title))
	if len(parts) != 2 || parts[0] != "episode" {
		return title
	}
	for _, character := range parts[1] {
		if (character < '0' || character > '9') && character != '.' {
			return title
		}
	}
	return "Chapter " + parts[1]
}

func loadSources(ctx context.Context, db *sql.DB, canonicalTitleID string) (map[string]source, error) {
	rows, err := db.QueryContext(ctx, `SELECT t.title_id,t.title,ts.connector,ts.connector_name,ts.manga_id,t.primary_connector,t.primary_manga_id
FROM canonical_titles t JOIN canonical_title_sources ts ON ts.title_id=t.title_id
JOIN bookmarks b ON b.connector=ts.connector AND b.manga_id=ts.manga_id
WHERE (? = '' OR t.title_id = ?)
ORDER BY t.title,ts.connector,ts.manga_id`, canonicalTitleID, canonicalTitleID)
	if err != nil {
		return nil, fmt.Errorf("read canonical title sources: %w", err)
	}
	defer rows.Close()
	result := make(map[string]source)
	for rows.Next() {
		var item source
		if err := rows.Scan(&item.titleID, &item.title, &item.connector, &item.connectorName, &item.mangaID, &item.primaryConnector, &item.primaryMangaID); err != nil {
			return nil, err
		}
		result[sourceKey(item.connector, item.mangaID)] = item
	}
	return result, rows.Err()
}

func loadArchives(ctx context.Context, db *sql.DB, sources map[string]source, root, canonicalTitleID string) ([]archive, report, error) {
	query := `SELECT connector,manga_id,title_key,title,download_path,page_count,file_size_bytes
FROM downloaded_chapters`
	args := []any{}
	if canonicalTitleID != "" {
		query += ` WHERE EXISTS (
			SELECT 1 FROM canonical_title_sources ts
			WHERE ts.title_id = ? AND ts.connector = downloaded_chapters.connector AND ts.manga_id = downloaded_chapters.manga_id
		)`
		args = append(args, canonicalTitleID)
	}
	query += ` ORDER BY connector,manga_id,title_key`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, report{}, fmt.Errorf("read downloaded chapter rows: %w", err)
	}
	defer rows.Close()
	result := report{Pairs: make([]pair, 0)}
	records := make([]archive, 0)
	for rows.Next() {
		var connector, mangaID, titleKey, title, path string
		var recordedPages int
		var size int64
		if err := rows.Scan(&connector, &mangaID, &titleKey, &title, &path, &recordedPages, &size); err != nil {
			return nil, report{}, err
		}
		sourceRecord, ok := sources[sourceKey(connector, mangaID)]
		if !ok || strings.TrimSpace(path) == "" {
			continue
		}
		absolutePath, err := filepath.Abs(path)
		if err != nil || !withinRoot(root, absolutePath) {
			result.OutsideRoot++
			continue
		}
		info, err := os.Lstat(absolutePath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				result.MissingFiles++
				continue
			}
			return nil, report{}, fmt.Errorf("inspect downloaded archive %q: %w", absolutePath, err)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			result.MissingFiles++
			continue
		}
		language := chapterLanguage(titleKey)
		if language == "" {
			continue
		}
		records = append(records, archive{
			TitleID: sourceRecord.titleID, Title: sourceRecord.title, Connector: connector, ConnectorName: sourceRecord.connectorName,
			MangaID: mangaID, ChapterTitle: title, TitleKey: titleKey, Language: language, Path: absolutePath,
			Bytes: info.Size(), RecordedPages: recordedPages, Primary: sourceRecord.primary(),
		})
	}
	return records, result, rows.Err()
}

func chapterLanguage(titleKey string) string {
	index := strings.LastIndex(titleKey, " lang ")
	if index < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(titleKey[index+len(" lang "):]))
}

func sourceKey(connector, mangaID string) string {
	return strings.ToLower(strings.TrimSpace(connector)) + "\x00" + strings.TrimSpace(mangaID)
}

func withinRoot(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != "." && relative != ".." && !filepath.IsAbs(relative) && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func openReadOnly(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absolute)}).String() + "?mode=ro"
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

func writeReport(path string, result report) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve report path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}
	file, err := os.OpenFile(absolute, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create report without overwriting: %w", err)
	}
	if err := json.NewEncoder(file).Encode(result); err != nil {
		_ = file.Close()
		_ = os.Remove(absolute)
		return fmt.Errorf("write report: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(absolute)
		return fmt.Errorf("sync report: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(absolute)
		return fmt.Errorf("close report: %w", err)
	}
	return nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
