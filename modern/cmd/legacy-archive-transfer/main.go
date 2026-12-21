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
	titleID, directoryName, extension       string
	sizeBytes, modifiedNS                   int64
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type transferItem struct {
	sourcePath, targetPath              string
	connector, mangaID, title, titleKey string
	chapterTitle, language              string
	status, reason                      string
	sizeBytes, modifiedNS               int64
	pageCount                           int
}

type planSummary struct {
	Database       string         `json:"database"`
	AuditManifest  string         `json:"auditManifest"`
	SourceRoot     string         `json:"sourceRoot"`
	TargetRoot     string         `json:"targetRoot"`
	Plan           string         `json:"plan"`
	Archives       int            `json:"archives"`
	Matched        int            `json:"matched"`
	Ready          int            `json:"readyForReview"`
	AlreadyTracked int            `json:"alreadyTracked"`
	NoChapter      int            `json:"noCachedChapter"`
	Ambiguous      int            `json:"ambiguousChapter"`
	StatusCounts   map[string]int `json:"statusCounts"`
	ElapsedMS      int64          `json:"elapsedMs"`
}

func main() {
	database := flag.String("database", "", "read-only HakuNeko library SQLite database")
	auditManifest := flag.String("audit-manifest", "", "read-only legacy archive audit manifest")
	targetRoot := flag.String("target-root", "", "canonical title archive root")
	plan := flag.String("plan", "", "new durable SQLite transfer plan path")
	flag.Parse()

	started := time.Now()
	result, err := buildTransferPlan(context.Background(), *database, *auditManifest, *targetRoot, *plan)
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

func buildTransferPlan(ctx context.Context, databasePath, auditPath, targetRoot, planPath string) (planSummary, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(auditPath) == "" || strings.TrimSpace(targetRoot) == "" || strings.TrimSpace(planPath) == "" {
		return planSummary{}, errors.New("database, audit-manifest, target-root, and plan are required")
	}
	var err error
	for label, path := range map[string]*string{"database": &databasePath, "audit manifest": &auditPath, "target root": &targetRoot, "plan": &planPath} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return planSummary{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	if databasePath == auditPath || databasePath == planPath || auditPath == planPath {
		return planSummary{}, errors.New("database, audit manifest, and plan must be different files")
	}
	targetInfo, err := os.Stat(targetRoot)
	if err != nil {
		return planSummary{}, fmt.Errorf("inspect canonical title root: %w", err)
	}
	if !targetInfo.IsDir() {
		return planSummary{}, fmt.Errorf("canonical title root %q is not a directory", targetRoot)
	}
	if pathWithinRoot(planPath, targetRoot) {
		return planSummary{}, errors.New("transfer plan must be stored outside the canonical title root")
	}
	if _, err := os.Lstat(planPath); err == nil {
		return planSummary{}, fmt.Errorf("refusing to overwrite existing transfer plan %q", planPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return planSummary{}, fmt.Errorf("inspect transfer plan path: %w", err)
	}

	db, err := openReadOnly(databasePath)
	if err != nil {
		return planSummary{}, fmt.Errorf("open library database read-only: %w", err)
	}
	defer db.Close()
	manifest, err := openReadOnly(auditPath)
	if err != nil {
		return planSummary{}, fmt.Errorf("open archive audit manifest read-only: %w", err)
	}
	defer manifest.Close()

	var auditedDatabase, sourceRoot, auditState string
	if err := manifest.QueryRowContext(ctx, `SELECT database_path,source_root,state FROM audit_meta WHERE id=1`).Scan(&auditedDatabase, &sourceRoot, &auditState); err != nil {
		return planSummary{}, fmt.Errorf("read archive audit source root: %w", err)
	}
	auditedDatabase, err = filepath.Abs(auditedDatabase)
	if err != nil {
		return planSummary{}, fmt.Errorf("resolve audited database path: %w", err)
	}
	if auditedDatabase != databasePath {
		return planSummary{}, fmt.Errorf("audit manifest references database %q, not %q", auditedDatabase, databasePath)
	}
	if auditState != "complete" {
		return planSummary{}, fmt.Errorf("archive audit manifest state is %q, not complete", auditState)
	}
	sourceRoot, err = filepath.Abs(sourceRoot)
	if err != nil {
		return planSummary{}, fmt.Errorf("resolve archive source root: %w", err)
	}
	if pathWithinRoot(planPath, sourceRoot) {
		return planSummary{}, errors.New("transfer plan must be stored outside the audited archive root")
	}
	archives, err := loadArchives(ctx, manifest)
	if err != nil {
		return planSummary{}, err
	}
	snapshot, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return planSummary{}, fmt.Errorf("begin read-only library snapshot: %w", err)
	}
	defer snapshot.Rollback()
	byTitle, byNumber, err := loadChapterIndex(ctx, snapshot)
	if err != nil {
		return planSummary{}, err
	}
	downloads, err := loadDownloadedIndex(ctx, snapshot)
	if err != nil {
		return planSummary{}, err
	}
	if err := snapshot.Commit(); err != nil {
		return planSummary{}, fmt.Errorf("finish read-only library snapshot: %w", err)
	}

	result := planSummary{Database: databasePath, AuditManifest: auditPath, SourceRoot: sourceRoot, TargetRoot: targetRoot, Plan: planPath, Archives: len(archives), StatusCounts: make(map[string]int)}
	items := make([]transferItem, 0, len(archives))
	for _, archive := range archives {
		item := transferItem{connector: archive.connector, mangaID: archive.mangaID, title: archive.title, status: "not-matched"}
		if sourcePath, ok := safeArchivePath(sourceRoot, archive.path); ok {
			item.sourcePath = sourcePath
		} else {
			item.sourcePath = archive.path
		}
		if archive.status != "matched" || archive.connector == "" || archive.mangaID == "" || archive.directoryName == "" {
			item.status = "blocked-title-identity"
			item.reason = "archive audit did not resolve a canonical source and title directory"
			items = append(items, item)
			continue
		}
		result.Matched++
		label := strings.TrimSuffix(filepath.Base(archive.path), filepath.Ext(archive.path))
		identity := sourceIdentity{connector: archive.connector, mangaID: archive.mangaID}
		candidates := exactChapterCandidates(byTitle, identity, label)
		if len(candidates) == 0 {
			candidates = ordinalChapterCandidates(byNumber, identity, label)
		}
		if language := archiveLanguage(label); language != "" {
			candidates = candidatesForLanguage(candidates, language)
		}
		candidates = uniqueChapterRecords(candidates)
		if len(candidates) == 0 {
			item.status = "no-cached-chapter"
			result.NoChapter++
			items = append(items, item)
			continue
		}
		if len(candidates) != 1 {
			item.status = "ambiguous-chapter"
			result.Ambiguous++
			items = append(items, item)
			continue
		}
		chapter := candidates[0]
		item.chapterTitle = chapter.title
		item.language = chapter.language
		if item.language == "" && archive.connector != "mangadex" {
			item.language = "en"
		}
		item.titleKey = domain.ChapterTitleKey(chapter.title, item.language)
		if _, ok := downloads[identity][item.titleKey]; ok {
			item.status = "already-tracked"
			result.AlreadyTracked++
			items = append(items, item)
			continue
		}
		sourcePath, ok := safeArchivePath(sourceRoot, archive.path)
		if !ok {
			item.status = "blocked-source-path"
			item.reason = "manifest source path escapes the audited archive root"
			items = append(items, item)
			continue
		}
		item.sourcePath = sourcePath
		info, err := os.Lstat(sourcePath)
		if err != nil {
			item.status = "blocked-source-unavailable"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		if !info.Mode().IsRegular() || info.Size() != archive.sizeBytes || info.ModTime().UnixNano() != archive.modifiedNS {
			item.status = "blocked-stale-audit"
			item.reason = "source type, size, or modification time differs from the audit snapshot"
			items = append(items, item)
			continue
		}
		item.sizeBytes, item.modifiedNS = info.Size(), info.ModTime().UnixNano()
		extension, supported := normalizedArchiveExtension(archive.extension)
		if !supported || (extension != ".cbz" && extension != ".cbr") {
			item.status = "blocked-unsupported-format"
			item.reason = "archive extension is not CBZ/ZIP or CBR/RAR"
			items = append(items, item)
			continue
		}
		if extension == ".cbr" {
			item.status = "blocked-reader-format"
			item.reason = "CBR/RAR page verification is not supported by the current Go reader"
			items = append(items, item)
			continue
		}
		item.pageCount, err = domain.CountCBZPages(sourcePath)
		if err != nil {
			item.status = "blocked-invalid-archive"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		if item.pageCount == 0 {
			item.status = "blocked-no-pages"
			item.reason = "valid ZIP archive contains no recognized page images"
			items = append(items, item)
			continue
		}
		item.targetPath, err = canonicalArchiveTarget(targetRoot, archive.directoryName, archive.connector, archive.mangaID, item.language, chapter.title, archive.extension)
		if err != nil {
			item.status = "blocked-target-path"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		if !pathWithinRoot(item.targetPath, targetRoot) {
			item.status = "blocked-target-path"
			item.reason = "canonical target path escapes the configured download root"
			items = append(items, item)
			continue
		}
		if _, err := os.Lstat(item.targetPath); err == nil {
			item.status = "blocked-target-exists"
			item.reason = "canonical target already exists and needs hash comparison"
			items = append(items, item)
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			item.status = "blocked-target-inspection"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		item.status = "ready"
		items = append(items, item)
	}

	duplicates := duplicateTargets(items)
	for index := range items {
		if items[index].status == "ready" && duplicates[items[index].targetPath] {
			items[index].status = "blocked-duplicate-target"
			items[index].reason = "multiple legacy archives resolve to the same canonical source/chapter path"
		}
	}
	for _, item := range items {
		result.StatusCounts[item.status]++
		if item.status == "ready" {
			result.Ready++
		}
	}
	if err := writePlan(ctx, planPath, result, items); err != nil {
		return planSummary{}, err
	}
	return result, nil
}

func loadArchives(ctx context.Context, manifest *sql.DB) ([]archiveRecord, error) {
	rows, err := manifest.QueryContext(ctx, `SELECT source_path,connector,manga_id,title,status,title_id,directory_name,extension,size_bytes,modified_ns FROM archives ORDER BY source_path`)
	if err != nil {
		return nil, fmt.Errorf("read audited archives: %w", err)
	}
	defer rows.Close()
	var result []archiveRecord
	for rows.Next() {
		var item archiveRecord
		if err := rows.Scan(&item.path, &item.connector, &item.mangaID, &item.title, &item.status, &item.titleID, &item.directoryName, &item.extension, &item.sizeBytes, &item.modifiedNS); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func loadChapterIndex(ctx context.Context, db queryer) (map[sourceIdentity]map[string][]chapterRecord, map[sourceIdentity]map[string][]chapterRecord, error) {
	byTitle := make(map[sourceIdentity]map[string][]chapterRecord)
	byNumber := make(map[sourceIdentity]map[string][]chapterRecord)
	rows, err := db.QueryContext(ctx, `SELECT connector,manga_id,chapter_id,title,language FROM chapters ORDER BY connector,manga_id,chapter_id,language`)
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

func normalizedArchiveExtension(extension string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(extension)) {
	case ".cbz", ".zip":
		return ".cbz", true
	case ".cbr", ".rar":
		return ".cbr", true
	default:
		return "", false
	}
}

func canonicalArchiveTarget(root, titleDirectory, connector, mangaID, language, chapterTitle, inputExtension string) (string, error) {
	extension, ok := normalizedArchiveExtension(inputExtension)
	if !ok {
		return "", fmt.Errorf("unsupported archive extension %q", inputExtension)
	}
	name, err := domain.ChapterArchiveFilename(chapterTitle, extension)
	if err != nil {
		return "", err
	}
	return filepath.Join(domain.CanonicalTitleSourceDirectory(root, titleDirectory, connector, mangaID, language), name), nil
}

func safeArchivePath(root, relative string) (string, bool) {
	if filepath.IsAbs(relative) {
		return "", false
	}
	joined := filepath.Join(root, filepath.FromSlash(relative))
	absolute, err := filepath.Abs(joined)
	if err != nil || !pathWithinRoot(absolute, root) {
		return "", false
	}
	return absolute, true
}

func pathWithinRoot(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func duplicateTargets(items []transferItem) map[string]bool {
	counts := make(map[string]int)
	for _, item := range items {
		if item.status == "ready" {
			counts[item.targetPath]++
		}
	}
	duplicates := make(map[string]bool)
	for target, count := range counts {
		if count > 1 {
			duplicates[target] = true
		}
	}
	return duplicates
}

func writePlan(ctx context.Context, path string, summary planSummary, items []transferItem) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create transfer plan directory: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".legacy-archive-transfer-*.sqlite")
	if err != nil {
		return fmt.Errorf("create temporary transfer plan: %w", err)
	}
	temporary := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	defer func() {
		for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
			_ = os.Remove(temporary + suffix)
		}
	}()

	planDB, err := sql.Open("sqlite", temporary)
	if err != nil {
		return fmt.Errorf("open temporary transfer plan: %w", err)
	}
	planDB.SetMaxOpenConns(1)
	defer func() {
		if closeErr := planDB.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()
	if _, err := planDB.ExecContext(ctx, `PRAGMA journal_mode=DELETE;
CREATE TABLE plan_meta(id INTEGER PRIMARY KEY CHECK(id=1),database_path TEXT NOT NULL,audit_manifest TEXT NOT NULL,source_root TEXT NOT NULL,target_root TEXT NOT NULL,created_at INTEGER NOT NULL,archives INTEGER NOT NULL,matched INTEGER NOT NULL,ready INTEGER NOT NULL,already_tracked INTEGER NOT NULL,no_chapter INTEGER NOT NULL,ambiguous INTEGER NOT NULL,status_counts_json TEXT NOT NULL);
CREATE TABLE transfer_items(source_path TEXT PRIMARY KEY,target_path TEXT NOT NULL,connector TEXT NOT NULL,manga_id TEXT NOT NULL,title TEXT NOT NULL,title_key TEXT NOT NULL,chapter_title TEXT NOT NULL,language TEXT NOT NULL,status TEXT NOT NULL,reason TEXT NOT NULL,size_bytes INTEGER NOT NULL,modified_ns INTEGER NOT NULL,page_count INTEGER NOT NULL);`); err != nil {
		return fmt.Errorf("create transfer plan schema: %w", err)
	}
	counts, err := json.Marshal(summary.StatusCounts)
	if err != nil {
		return err
	}
	if _, err := planDB.ExecContext(ctx, `INSERT INTO plan_meta(id,database_path,audit_manifest,source_root,target_root,created_at,archives,matched,ready,already_tracked,no_chapter,ambiguous,status_counts_json) VALUES(1,?,?,?,?,?,?,?,?,?,?,?,?)`, summary.Database, summary.AuditManifest, summary.SourceRoot, summary.TargetRoot, time.Now().UTC().Unix(), summary.Archives, summary.Matched, summary.Ready, summary.AlreadyTracked, summary.NoChapter, summary.Ambiguous, string(counts)); err != nil {
		return fmt.Errorf("write transfer plan metadata: %w", err)
	}
	tx, err := planDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transfer plan item transaction: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO transfer_items(source_path,target_path,connector,manga_id,title,title_key,chapter_title,language,status,reason,size_bytes,modified_ns,page_count) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, item := range items {
		if _, err := stmt.ExecContext(ctx, item.sourcePath, item.targetPath, item.connector, item.mangaID, item.title, item.titleKey, item.chapterTitle, item.language, item.status, item.reason, item.sizeBytes, item.modifiedNS, item.pageCount); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return fmt.Errorf("write planned archive %q: %w", item.sourcePath, err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transfer plan: %w", err)
	}
	if err := planDB.Close(); err != nil {
		return err
	}
	if err := os.Link(temporary, path); err != nil {
		return fmt.Errorf("publish transfer plan without overwriting an existing plan: %w", err)
	}
	if err := os.Remove(temporary); err != nil {
		return fmt.Errorf("remove temporary plan link %q: %w", temporary, err)
	}
	return nil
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
