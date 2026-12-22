package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	_ "modernc.org/sqlite"
)

type options struct {
	database string
	root     string
	manifest string
}

type migrationSummary struct {
	Mode          string                 `json:"mode"`
	Manifest      string                 `json:"manifest"`
	Planned       int                    `json:"planned"`
	Items         []migrationFilePreview `json:"items,omitempty"`
	Moved         int                    `json:"moved"`
	Verified      int                    `json:"verified"`
	InodeRemapped int                    `json:"inodeRemapped,omitempty"`
	Already       int                    `json:"alreadyAtTarget"`
	Blocked       int                    `json:"blocked"`
	RolledBack    int                    `json:"rolledBack"`
	ElapsedMS     int64                  `json:"elapsedMs"`
	Plan          *migrationPlanReport   `json:"plan,omitempty"`
}

type migrationFilePreview struct {
	Connector      string `json:"connector"`
	MangaID        string `json:"mangaId"`
	TitleKey       string `json:"titleKey"`
	Title          string `json:"title"`
	Language       string `json:"language"`
	Source         string `json:"source"`
	Target         string `json:"target"`
	Bytes          int64  `json:"bytes"`
	SourceMismatch string `json:"sourceMismatch,omitempty"`
}

type migrationPlanReport struct {
	Database        string                        `json:"database"`
	DownloadRoot    string                        `json:"downloadRoot"`
	State           string                        `json:"state"`
	Total           int                           `json:"totalFiles"`
	ByConnector     []migrationConnectorReport    `json:"byConnector"`
	SampleMoves     []migrationSampleMove         `json:"sampleMoves,omitempty"`
	Blocked         []migrationBlockedReport      `json:"blockedItems,omitempty"`
	BlockedMore     int                           `json:"blockedItemsOmitted,omitempty"`
	BlockedByReason []migrationBlockedReasonCount `json:"blockedByReason,omitempty"`
}

type migrationConnectorReport struct {
	Connector  string `json:"connector"`
	Planned    int    `json:"planned"`
	Already    int    `json:"alreadyAtTarget"`
	Moved      int    `json:"moved"`
	Verified   int    `json:"verified"`
	Blocked    int    `json:"blocked"`
	RolledBack int    `json:"rolledBack"`
}

type migrationSampleMove struct {
	State  string `json:"state"`
	Source string `json:"source"`
	Target string `json:"target"`
	Bytes  int64  `json:"bytes"`
}

type migrationBlockedReport struct {
	Connector  string                      `json:"connector,omitempty"`
	Source     string                      `json:"source"`
	Target     string                      `json:"target,omitempty"`
	Reason     string                      `json:"reason"`
	References []migrationBlockedReference `json:"references,omitempty"`
}

type migrationBlockedReference struct {
	Connector        string `json:"connector"`
	MangaID          string `json:"mangaId"`
	CanonicalTitleID string `json:"canonicalTitleId,omitempty"`
	Language         string `json:"language"`
}

type migrationBlockedReasonCount struct {
	Category string                   `json:"category"`
	Count    int                      `json:"count"`
	Samples  []migrationBlockedReport `json:"samples,omitempty"`
}

type fileMove struct {
	ID            int64
	Connector     string
	MangaID       string
	TitleKey      string
	Title         string
	Language      string
	DirectoryName string
	DBRefsJSON    string
	SourcePath    string
	TargetPath    string
	Device        uint64
	Inode         uint64
	Size          int64
	ModifiedNS    int64
	State         string
	Error         string
}

type databasePathReference struct {
	Table     string `json:"table"`
	Connector string `json:"connector"`
	MangaID   string `json:"mangaId"`
	TitleKey  string `json:"titleKey,omitempty"`
	ChapterID string `json:"chapterId,omitempty"`
	Language  string `json:"language,omitempty"`
	Path      string `json:"path"`
}

type candidate struct {
	connector, mangaID, titleKey, title, language, directoryName string
	oldPath, targetPath                                          string
	dbRefs                                                       []databasePathReference
	device, inode                                                uint64
	size, modifiedNS                                             int64
	state, reason                                                string
	variantPath                                                  bool
}

type sqliteQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func main() {
	mode := flag.String("mode", "", "plan, report, list, apply, verify, verify-rollback, or rollback")
	database := flag.String("database", "", "HakuNeko library SQLite path")
	root := flag.String("download-root", "", "configured downloads root")
	manifest := flag.String("manifest", "", "durable SQLite migration manifest")
	flag.Parse()

	started := time.Now()
	ctx := context.Background()
	config := options{database: *database, root: *root, manifest: *manifest}
	var summary migrationSummary
	var err error
	switch *mode {
	case "plan":
		summary, err = createPlan(ctx, config)
	case "apply":
		summary, err = applyPlan(ctx, config)
	case "verify":
		summary, err = verifyPlan(ctx, config)
	case "report":
		summary, err = reportPlan(ctx, config)
	case "list":
		summary, err = listPlan(ctx, config)
	case "verify-rollback":
		summary, err = verifyRollbackPlan(ctx, config)
	case "rollback":
		summary, err = rollbackPlan(ctx, config)
	default:
		err = fmt.Errorf("unsupported migration mode %q", *mode)
	}
	summary.ElapsedMS = time.Since(started).Milliseconds()
	summary.Mode = *mode
	summary.Manifest = config.manifest
	_ = json.NewEncoder(os.Stdout).Encode(summary)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func validateOptions(config options) (options, error) {
	if config.database == "" || config.root == "" || config.manifest == "" {
		return config, errors.New("database, download-root, and manifest are required")
	}
	var err error
	config.database, err = filepath.Abs(config.database)
	if err != nil {
		return config, fmt.Errorf("resolve database path: %w", err)
	}
	config.root, err = filepath.Abs(config.root)
	if err != nil {
		return config, fmt.Errorf("resolve download root: %w", err)
	}
	config.manifest, err = filepath.Abs(config.manifest)
	if err != nil {
		return config, fmt.Errorf("resolve manifest path: %w", err)
	}
	rootInfo, err := os.Stat(config.root)
	if err != nil {
		return config, fmt.Errorf("inspect download root: %w", err)
	}
	if !rootInfo.IsDir() {
		return config, fmt.Errorf("download root %q is not a directory", config.root)
	}
	return config, nil
}

func createPlan(ctx context.Context, raw options) (migrationSummary, error) {
	started := time.Now()
	config, err := validateOptions(raw)
	if err != nil {
		return migrationSummary{}, err
	}
	if _, err := os.Stat(config.manifest); err == nil {
		return migrationSummary{}, fmt.Errorf("manifest already exists; refusing to overwrite durable plan %q", config.manifest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return migrationSummary{}, fmt.Errorf("inspect manifest path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(config.manifest), 0o700); err != nil {
		return migrationSummary{}, fmt.Errorf("create manifest directory: %w", err)
	}
	manifestFile, err := os.OpenFile(config.manifest, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return migrationSummary{}, fmt.Errorf("create migration manifest: %w", err)
	}
	if err := manifestFile.Close(); err != nil {
		return migrationSummary{}, err
	}
	keepManifest := false
	defer func() {
		if keepManifest {
			return
		}
		for _, path := range []string{config.manifest, config.manifest + "-journal", config.manifest + "-wal", config.manifest + "-shm"} {
			_ = os.Remove(path)
		}
	}()
	manifest, err := openManifest(config.manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	defer manifest.Close()
	if err := createManifestSchema(ctx, manifest, config); err != nil {
		return migrationSummary{}, err
	}
	live, err := openReadOnlySQLite(config.database)
	if err != nil {
		return migrationSummary{}, fmt.Errorf("open library database read-only: %w", err)
	}
	defer live.Close()
	snapshot, err := live.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return migrationSummary{}, fmt.Errorf("begin consistent library snapshot: %w", err)
	}
	candidates, err := loadCandidates(ctx, snapshot, config.root)
	if err != nil {
		_ = snapshot.Rollback()
		return migrationSummary{}, err
	}
	if err := snapshot.Commit(); err != nil {
		return migrationSummary{}, fmt.Errorf("finish consistent library snapshot: %w", err)
	}
	if err := inspectCandidates(config.root, candidates); err != nil {
		return migrationSummary{}, err
	}
	if err := markDuplicateTargets(candidates); err != nil {
		return migrationSummary{}, err
	}
	if err := inspectVariantTargets(config.root, candidates); err != nil {
		return migrationSummary{}, err
	}
	tx, err := manifest.BeginTx(ctx, nil)
	if err != nil {
		return migrationSummary{}, err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO file_moves(connector,manga_id,title_key,title,language,directory_name,database_refs_json,source_path,target_path,device,inode,size_bytes,modified_ns,state,error) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return migrationSummary{}, err
	}
	summary := migrationSummary{}
	for _, item := range candidates {
		sort.Slice(item.dbRefs, func(i, j int) bool {
			left, right := item.dbRefs[i], item.dbRefs[j]
			if left.Table != right.Table {
				return left.Table < right.Table
			}
			if left.Connector != right.Connector {
				return left.Connector < right.Connector
			}
			if left.MangaID != right.MangaID {
				return left.MangaID < right.MangaID
			}
			if left.TitleKey != right.TitleKey {
				return left.TitleKey < right.TitleKey
			}
			if left.ChapterID != right.ChapterID {
				return left.ChapterID < right.ChapterID
			}
			return left.Language < right.Language
		})
		encodedRefs, err := json.Marshal(item.dbRefs)
		if err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return migrationSummary{}, fmt.Errorf("encode database references for %q: %w", item.oldPath, err)
		}
		if _, err := stmt.ExecContext(ctx, item.connector, item.mangaID, item.titleKey, item.title, item.language, item.directoryName, string(encodedRefs), item.oldPath, item.targetPath, item.device, item.inode, item.size, item.modifiedNS, item.state, item.reason); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return migrationSummary{}, fmt.Errorf("write migration row for %q: %w", item.oldPath, err)
		}
		switch item.state {
		case "planned":
			summary.Planned++
		case "already":
			summary.Already++
		case "blocked":
			summary.Blocked++
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		return migrationSummary{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE migration_meta SET state='planned',updated_at=? WHERE id=1`, time.Now().UTC().Unix()); err != nil {
		_ = tx.Rollback()
		return migrationSummary{}, err
	}
	if err := tx.Commit(); err != nil {
		return migrationSummary{}, err
	}
	keepManifest = true
	summary.ElapsedMS = time.Since(started).Milliseconds()
	return summary, nil
}

func openReadOnlySQLite(path string) (*sql.DB, error) {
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

func openManifest(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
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

func createManifestSchema(ctx context.Context, db *sql.DB, config options) error {
	_, err := db.ExecContext(ctx, `
CREATE TABLE migration_meta (
  id INTEGER PRIMARY KEY CHECK(id=1),
  database_path TEXT NOT NULL,
  download_root TEXT NOT NULL,
  state TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE file_moves (
  move_id INTEGER PRIMARY KEY,
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  title_key TEXT NOT NULL,
  title TEXT NOT NULL,
  language TEXT NOT NULL,
  directory_name TEXT NOT NULL,
  database_refs_json TEXT NOT NULL,
  source_path TEXT NOT NULL,
  target_path TEXT NOT NULL,
  device INTEGER NOT NULL DEFAULT 0,
  inode INTEGER NOT NULL DEFAULT 0,
  size_bytes INTEGER NOT NULL DEFAULT 0,
  modified_ns INTEGER NOT NULL DEFAULT 0,
  state TEXT NOT NULL,
  error TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX idx_title_storage_moves_source ON file_moves(source_path);
CREATE INDEX idx_title_storage_moves_state ON file_moves(state,move_id);
`)
	if err != nil {
		return fmt.Errorf("create migration manifest tables: %w", err)
	}
	now := time.Now().UTC().Unix()
	_, err = db.ExecContext(ctx, `INSERT INTO migration_meta(id,database_path,download_root,state,created_at,updated_at) VALUES(1,?,?,'planning',?,?)`, config.database, config.root, now, now)
	return err
}

func reportPlan(ctx context.Context, raw options) (migrationSummary, error) {
	started := time.Now()
	config, manifest, live, err := openMigration(ctx, raw, false)
	if err != nil {
		return migrationSummary{}, err
	}
	defer manifest.Close()
	defer live.Close()
	titleIDs, err := canonicalTitleIDs(ctx, live)
	if err != nil {
		return migrationSummary{}, err
	}
	state, err := migrationState(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	moves, err := listMoves(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	report := &migrationPlanReport{Database: config.database, DownloadRoot: config.root, State: state, Total: len(moves)}
	byConnector := make(map[string]*migrationConnectorReport)
	byBlockedReason := make(map[string]*migrationBlockedReasonCount)
	for _, move := range moves {
		if len(report.SampleMoves) < 6 && move.State != "blocked" {
			report.SampleMoves = append(report.SampleMoves, migrationSampleMove{State: move.State, Source: move.SourcePath, Target: move.TargetPath, Bytes: move.Size})
		}
		item := byConnector[move.Connector]
		if item == nil {
			item = &migrationConnectorReport{Connector: move.Connector}
			byConnector[move.Connector] = item
		}
		switch move.State {
		case "planned":
			item.Planned++
		case "already":
			item.Already++
		case "moved":
			item.Moved++
		case "verified":
			item.Verified++
		case "blocked":
			item.Blocked++
			category := blockedReasonCategory(move.Error)
			reasonCount := byBlockedReason[category]
			if reasonCount == nil {
				reasonCount = &migrationBlockedReasonCount{Category: category}
				byBlockedReason[category] = reasonCount
			}
			reasonCount.Count++
			if len(reasonCount.Samples) < 3 {
				reasonCount.Samples = append(reasonCount.Samples, blockedMoveReport(move, titleIDs))
			}
			if len(report.Blocked) < 30 {
				report.Blocked = append(report.Blocked, blockedMoveReport(move, titleIDs))
			} else {
				report.BlockedMore++
			}
		case "rolled_back":
			item.RolledBack++
		}
	}
	for _, item := range byConnector {
		report.ByConnector = append(report.ByConnector, *item)
	}
	sort.Slice(report.ByConnector, func(i, j int) bool { return report.ByConnector[i].Connector < report.ByConnector[j].Connector })
	for _, item := range byBlockedReason {
		report.BlockedByReason = append(report.BlockedByReason, *item)
	}
	sort.Slice(report.BlockedByReason, func(i, j int) bool { return report.BlockedByReason[i].Category < report.BlockedByReason[j].Category })
	return migrationSummary{Mode: "report", Manifest: config.manifest, Plan: report, ElapsedMS: time.Since(started).Milliseconds()}, nil
}

func listPlan(ctx context.Context, raw options) (migrationSummary, error) {
	started := time.Now()
	config, manifest, live, err := openMigration(ctx, raw, false)
	if err != nil {
		return migrationSummary{}, err
	}
	defer manifest.Close()
	defer live.Close()
	state, err := migrationState(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	if state != "planned" {
		return migrationSummary{}, fmt.Errorf("cannot list pending title-storage moves from manifest state %q; expected planned", state)
	}
	moves, err := listPlannedMoves(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	return migrationSummary{Mode: "list", Manifest: config.manifest, Planned: len(moves), Items: moves, ElapsedMS: time.Since(started).Milliseconds()}, nil
}

func listPlannedMoves(ctx context.Context, manifest *sql.DB) ([]migrationFilePreview, error) {
	moves, err := listMoves(ctx, manifest)
	if err != nil {
		return nil, err
	}
	result := make([]migrationFilePreview, 0)
	for _, move := range moves {
		if move.State != "planned" {
			continue
		}
		preview := migrationFilePreview{
			Connector: move.Connector,
			MangaID:   move.MangaID,
			TitleKey:  move.TitleKey,
			Title:     move.Title,
			Language:  move.Language,
			Source:    move.SourcePath,
			Target:    move.TargetPath,
			Bytes:     move.Size,
		}
		info, err := os.Lstat(move.SourcePath)
		if err != nil {
			preview.SourceMismatch = fmt.Sprintf("inspect current source: %v", err)
		} else {
			preview.SourceMismatch = recordedFileMismatch(info, move)
		}
		result = append(result, preview)
	}
	return result, nil
}

func canonicalTitleIDs(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT connector,manga_id,title_id FROM canonical_title_sources ORDER BY connector,manga_id`)
	if err != nil {
		return nil, fmt.Errorf("read canonical source mappings: %w", err)
	}
	defer rows.Close()
	result := make(map[string]string)
	for rows.Next() {
		var connector, mangaID, titleID string
		if err := rows.Scan(&connector, &mangaID, &titleID); err != nil {
			return nil, err
		}
		result[canonicalSourceKey(connector, mangaID)] = titleID
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func canonicalSourceKey(connector, mangaID string) string {
	return connector + "\x00" + mangaID
}

func blockedMoveReport(move fileMove, titleIDs map[string]string) migrationBlockedReport {
	var databaseRefs []databasePathReference
	_ = json.Unmarshal([]byte(move.DBRefsJSON), &databaseRefs)
	bySource := make(map[string]migrationBlockedReference)
	for _, ref := range databaseRefs {
		if ref.Connector == "" || ref.MangaID == "" {
			continue
		}
		language := strings.ToLower(strings.TrimSpace(ref.Language))
		if language == "" {
			if _, suffix, found := strings.Cut(strings.ToLower(ref.TitleKey), " lang "); found {
				language = strings.TrimSpace(suffix)
			}
		}
		if language == "" {
			language = "unknown"
		}
		key := canonicalSourceKey(ref.Connector, ref.MangaID) + "\x00" + language
		if _, found := bySource[key]; found {
			continue
		}
		bySource[key] = migrationBlockedReference{
			Connector:        ref.Connector,
			MangaID:          ref.MangaID,
			CanonicalTitleID: titleIDs[canonicalSourceKey(ref.Connector, ref.MangaID)],
			Language:         language,
		}
	}
	references := make([]migrationBlockedReference, 0, len(bySource))
	for _, ref := range bySource {
		references = append(references, ref)
	}
	sort.Slice(references, func(i, j int) bool {
		if references[i].Connector != references[j].Connector {
			return references[i].Connector < references[j].Connector
		}
		if references[i].MangaID != references[j].MangaID {
			return references[i].MangaID < references[j].MangaID
		}
		return references[i].Language < references[j].Language
	})
	return migrationBlockedReport{Connector: move.Connector, Source: move.SourcePath, Target: move.TargetPath, Reason: move.Error, References: references}
}

func blockedReasonCategory(reason string) string {
	switch {
	case strings.HasPrefix(reason, "source file is missing or unreadable:"):
		return "source missing or unreadable"
	case strings.HasPrefix(reason, "multiple source archives resolve to the same title path:"):
		return "multiple archives share a destination"
	case strings.HasPrefix(reason, "destination already exists;"):
		return "destination already exists"
	case strings.HasPrefix(reason, "inspect destination:"):
		return "destination inspection failed"
	case reason == "no canonical title mapping exists for this source bookmark":
		return "missing canonical title mapping"
	case reason == "source path is outside the configured download root":
		return "source outside download root"
	case reason == "computed destination is outside the configured download root":
		return "destination outside download root"
	case reason == "source path is not a regular file":
		return "source is not a regular file"
	case reason == "filesystem identity is unavailable on this platform":
		return "filesystem identity unavailable"
	case reason == "one archive path is referenced by different source bookmarks":
		return "archive path shared by source bookmarks"
	case reason == "one archive path is referenced by different languages":
		return "archive path shared by languages"
	case reason == "one archive path resolves to different canonical title directories":
		return "archive path has conflicting canonical titles"
	default:
		return "other"
	}
}

func loadCandidates(ctx context.Context, db sqliteQueryer, root string) ([]*candidate, error) {
	var canonicalSources int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='canonical_title_sources'`).Scan(&canonicalSources); err != nil {
		return nil, err
	}
	if canonicalSources == 0 {
		return nil, errors.New("canonical title schema is not installed; deploy the title index first")
	}
	candidates := make(map[string]*candidate)
	rows, err := db.QueryContext(ctx, `SELECT d.connector,d.manga_id,d.title_key,d.title,d.download_path,COALESCE(t.directory_name,''),
COALESCE((SELECT c.language FROM chapters c WHERE c.connector=d.connector AND c.manga_id=d.manga_id AND c.download_path=d.download_path AND c.language<>'' ORDER BY c.updated_at DESC LIMIT 1),'')
FROM downloaded_chapters d LEFT JOIN canonical_title_sources ts ON ts.connector=d.connector AND ts.manga_id=d.manga_id LEFT JOIN canonical_titles t ON t.title_id=ts.title_id
WHERE d.download_path<>'' ORDER BY d.connector,d.manga_id,d.title_key`)
	if err != nil {
		return nil, fmt.Errorf("read downloaded chapter paths: %w", err)
	}
	for rows.Next() {
		var connector, mangaID, titleKey, title, oldDBPath, directoryName, language string
		if err := rows.Scan(&connector, &mangaID, &titleKey, &title, &oldDBPath, &directoryName, &language); err != nil {
			_ = rows.Close()
			return nil, err
		}
		item := addCandidate(candidates, root, connector, mangaID, titleKey, title, language, directoryName, oldDBPath)
		item.dbRefs = append(item.dbRefs, databasePathReference{Table: "downloaded_chapters", Connector: connector, MangaID: mangaID, TitleKey: titleKey, Language: language, Path: oldDBPath})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, `SELECT c.connector,c.manga_id,c.chapter_id,c.title,c.language,c.download_path,COALESCE(t.directory_name,'')
FROM chapters c LEFT JOIN canonical_title_sources ts ON ts.connector=c.connector AND ts.manga_id=c.manga_id LEFT JOIN canonical_titles t ON t.title_id=ts.title_id
WHERE c.download_path<>''
ORDER BY c.connector,c.manga_id,c.chapter_id,c.language`)
	if err != nil {
		return nil, fmt.Errorf("read chapter-state paths: %w", err)
	}
	for rows.Next() {
		var connector, mangaID, chapterID, title, language, oldDBPath, directoryName string
		if err := rows.Scan(&connector, &mangaID, &chapterID, &title, &language, &oldDBPath, &directoryName); err != nil {
			_ = rows.Close()
			return nil, err
		}
		titleKey := domain.ChapterTitleKey(title, language)
		item := addCandidate(candidates, root, connector, mangaID, titleKey, title, language, directoryName, oldDBPath)
		item.dbRefs = append(item.dbRefs, databasePathReference{Table: "chapters", Connector: connector, MangaID: mangaID, ChapterID: chapterID, Language: language, Path: oldDBPath})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	result := make([]*candidate, 0, len(candidates))
	for _, item := range candidates {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].oldPath < result[j].oldPath })
	return result, nil
}

func addCandidate(candidates map[string]*candidate, root, connector, mangaID, titleKey, title, language, directoryName, oldDBPath string) *candidate {
	oldPath := oldDBPath
	if !filepath.IsAbs(oldPath) {
		oldPath = filepath.Join(root, oldPath)
	}
	oldPath = filepath.Clean(oldPath)
	item := candidates[oldPath]
	if item == nil {
		item = &candidate{connector: connector, mangaID: mangaID, titleKey: titleKey, title: title, language: language, directoryName: directoryName, oldPath: oldPath, state: "planned"}
		candidates[oldPath] = item
	} else if item.directoryName != "" && directoryName != "" && item.directoryName != directoryName {
		item.state = "blocked"
		item.reason = "one archive path resolves to different canonical title directories"
	} else if item.language != "" && language != "" && !strings.EqualFold(item.language, language) {
		item.state = "blocked"
		item.reason = "one archive path is referenced by different languages"
	} else if item.connector != connector || item.mangaID != mangaID {
		// Multiple source bookmarks may intentionally share one physical archive
		// when they resolve to the same canonical title and language. Keep every
		// database reference and migrate the shared file once.
	}
	if item.titleKey == "" {
		item.titleKey = titleKey
	}
	if item.title == "" {
		item.title = title
	}
	if item.language == "" {
		item.language = language
	}
	if item.directoryName == "" {
		item.directoryName = directoryName
	}
	return item
}

func inspectCandidates(root string, candidates []*candidate) error {
	checker, err := newRootPathChecker(root)
	if err != nil {
		return err
	}
	for _, item := range candidates {
		if item.state == "blocked" {
			continue
		}
		if item.directoryName == "" {
			block(item, "no canonical title mapping exists for this source bookmark")
			continue
		}
		if !checker.contains(item.oldPath) {
			block(item, "source path is outside the configured download root")
			continue
		}
		info, err := os.Lstat(item.oldPath)
		if err != nil {
			block(item, "source file is missing or unreadable: "+err.Error())
			continue
		}
		if !info.Mode().IsRegular() {
			block(item, "source path is not a regular file")
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			block(item, "filesystem identity is unavailable on this platform")
			continue
		}
		item.device = uint64(stat.Dev)
		item.inode = stat.Ino
		item.size = info.Size()
		item.modifiedNS = info.ModTime().UnixNano()
		language := strings.ToLower(strings.TrimSpace(item.language))
		if language == "" {
			if _, suffix, found := strings.Cut(strings.ToLower(item.titleKey), " lang "); found {
				language = strings.TrimSpace(suffix)
			}
		}
		if language == "" {
			language = "unknown"
		}
		destinationDir := domain.CanonicalTitleSourceDirectory(root, item.directoryName, item.connector, item.mangaID, language)
		item.targetPath = filepath.Join(destinationDir, filepath.Base(item.oldPath))
		if item.oldPath == item.targetPath {
			item.state = "already"
			continue
		}
		if !checker.contains(item.targetPath) {
			block(item, "computed destination is outside the configured download root")
			continue
		}
		if _, err := os.Lstat(item.targetPath); err == nil {
			block(item, "destination already exists; refusing to overwrite it")
		} else if !errors.Is(err, os.ErrNotExist) {
			block(item, "inspect destination: "+err.Error())
		}
	}
	return nil
}

type rootPathChecker struct {
	rootAbs  string
	rootReal string
	resolved map[string]string
}

func newRootPathChecker(root string) (*rootPathChecker, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return nil, err
	}
	return &rootPathChecker{rootAbs: filepath.Clean(rootAbs), rootReal: filepath.Clean(realRoot), resolved: map[string]string{filepath.Clean(rootAbs): filepath.Clean(realRoot)}}, nil
}

func (checker *rootPathChecker) contains(path string) bool {
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	pathAbs = filepath.Clean(pathAbs)
	lexicalRel, err := filepath.Rel(checker.rootAbs, pathAbs)
	if err != nil || lexicalRel == "." || lexicalRel == ".." || strings.HasPrefix(lexicalRel, ".."+string(filepath.Separator)) {
		return false
	}
	candidate := filepath.Dir(pathAbs)
	for {
		if _, err := os.Lstat(candidate); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return false
		}
		candidate = parent
	}
	candidate = filepath.Clean(candidate)
	realAncestor, cached := checker.resolved[candidate]
	if !cached {
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return false
		}
		realAncestor = filepath.Clean(resolved)
		checker.resolved[candidate] = realAncestor
	}
	realAncestorRel, err := filepath.Rel(checker.rootReal, realAncestor)
	if err != nil || realAncestorRel == ".." || strings.HasPrefix(realAncestorRel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func markDuplicateTargets(candidates []*candidate) error {
	byTarget := make(map[string][]*candidate)
	for _, item := range candidates {
		if item.targetPath != "" && item.state != "blocked" {
			byTarget[item.targetPath] = append(byTarget[item.targetPath], item)
		}
	}
	for target, items := range byTarget {
		if len(items) < 2 {
			continue
		}
		for _, item := range items {
			item.targetPath = collisionVariantPath(target, item.oldPath)
			item.variantPath = true
		}
	}
	byVariantTarget := make(map[string][]*candidate)
	for _, item := range candidates {
		if item.targetPath != "" && item.state != "blocked" {
			byVariantTarget[item.targetPath] = append(byVariantTarget[item.targetPath], item)
		}
	}
	for target, items := range byVariantTarget {
		if len(items) < 2 {
			continue
		}
		for _, item := range items {
			block(item, "stable variant paths still collide: "+target)
		}
	}
	return nil
}

func collisionVariantPath(targetPath, sourcePath string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(sourcePath)))
	variantID := hex.EncodeToString(sum[:8])
	return filepath.Join(filepath.Dir(targetPath), "_variants", variantID, filepath.Base(targetPath))
}

func inspectVariantTargets(root string, candidates []*candidate) error {
	checker, err := newRootPathChecker(root)
	if err != nil {
		return err
	}
	for _, item := range candidates {
		if !item.variantPath || item.state == "blocked" {
			continue
		}
		if !checker.contains(item.targetPath) {
			block(item, "computed destination is outside the configured download root")
			continue
		}
		if _, err := os.Lstat(item.targetPath); err == nil {
			block(item, "destination already exists; refusing to overwrite it")
		} else if !errors.Is(err, os.ErrNotExist) {
			block(item, "inspect destination: "+err.Error())
		}
	}
	return nil
}

func block(item *candidate, reason string) {
	item.state = "blocked"
	item.reason = reason
}

func applyPlan(ctx context.Context, raw options) (migrationSummary, error) {
	started := time.Now()
	config, manifest, live, err := openMigration(ctx, raw, true)
	if err != nil {
		return migrationSummary{}, err
	}
	defer manifest.Close()
	defer live.Close()
	state, err := migrationState(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	if state != "planned" && state != "applied" {
		return migrationSummary{}, fmt.Errorf("cannot apply a migration manifest in state %q", state)
	}
	moves, err := listMoves(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	checker, err := newRootPathChecker(config.root)
	if err != nil {
		return migrationSummary{}, err
	}
	summary := migrationSummary{}
	for index, move := range moves {
		switch move.State {
		case "blocked":
			summary.Blocked++
			continue
		case "verified":
			summary.Verified++
			continue
		case "already":
			refs, err := decodeDatabasePathRefs(move.DBRefsJSON)
			if err != nil {
				return summary, err
			}
			if err := reconcileAlreadyPathRefs(ctx, live, refs, move.TargetPath); err != nil {
				return summary, fmt.Errorf("reconcile already-migrated path %q: %w", move.SourcePath, err)
			}
			summary.Already++
			continue
		case "moved":
			remapped, err := ensureMoveApplied(ctx, live, manifest, config, checker, move)
			if err != nil {
				if remapped {
					summary.InodeRemapped++
				}
				return summary, err
			}
			if remapped {
				summary.InodeRemapped++
			}
			summary.Moved++
			continue
		case "planned":
		default:
			continue
		}
		remapped, err := ensureMoveApplied(ctx, live, manifest, config, checker, move)
		if err != nil {
			if remapped {
				summary.InodeRemapped++
			}
			return summary, err
		}
		if remapped {
			summary.InodeRemapped++
		}
		summary.Moved++
		if (index+1)%1000 == 0 {
			fmt.Fprintf(os.Stderr, "title storage migration: %d/%d paths processed\n", index+1, len(moves))
		}
	}
	if _, err := manifest.ExecContext(ctx, `UPDATE migration_meta SET state='applied',updated_at=? WHERE id=1`, time.Now().UTC().Unix()); err != nil {
		return summary, err
	}
	summary.ElapsedMS = time.Since(started).Milliseconds()
	return summary, nil
}

func ensureMoveApplied(ctx context.Context, live, manifest *sql.DB, config options, checker *rootPathChecker, move fileMove) (bool, error) {
	if move.TargetPath == "" || move.SourcePath == "" {
		return false, fmt.Errorf("migration row %d has an incomplete path and is marked %s", move.ID, move.State)
	}
	if !checker.contains(move.SourcePath) || !checker.contains(move.TargetPath) {
		return false, fmt.Errorf("migration row %d escapes the configured root", move.ID)
	}
	sourceInfo, sourceErr := os.Lstat(move.SourcePath)
	targetInfo, targetErr := os.Lstat(move.TargetPath)
	inodeRemapped := false
	if sourceErr == nil {
		updated, remapped, err := remapMoveAfterSSHFSRemount(ctx, manifest, move, sourceInfo, move.SourcePath)
		if err != nil {
			return false, err
		}
		move, inodeRemapped = updated, inodeRemapped || remapped
		if targetErr == nil {
			return inodeRemapped, fmt.Errorf("destination exists while source still exists: %q", move.TargetPath)
		}
		if !errors.Is(targetErr, os.ErrNotExist) {
			return inodeRemapped, fmt.Errorf("inspect destination %q: %w", move.TargetPath, targetErr)
		}
		if err := os.MkdirAll(filepath.Dir(move.TargetPath), 0o700); err != nil {
			return inodeRemapped, fmt.Errorf("create destination directory %q: %w", filepath.Dir(move.TargetPath), err)
		}
		parentInfo, err := os.Stat(filepath.Dir(move.TargetPath))
		if err != nil {
			return inodeRemapped, err
		}
		parentStat, parentOK := parentInfo.Sys().(*syscall.Stat_t)
		sourceStat, sourceOK := sourceInfo.Sys().(*syscall.Stat_t)
		if !parentOK || !sourceOK || parentStat.Dev != sourceStat.Dev {
			return inodeRemapped, fmt.Errorf("source and destination are not on the same filesystem: %q", move.SourcePath)
		}
		if err := os.Rename(move.SourcePath, move.TargetPath); err != nil {
			return inodeRemapped, fmt.Errorf("move %q to %q: %w", move.SourcePath, move.TargetPath, err)
		}
		targetInfo, targetErr = os.Lstat(move.TargetPath)
		if targetErr != nil {
			return inodeRemapped, fmt.Errorf("inspect moved file at %q: %w", move.TargetPath, targetErr)
		}
		updated, remapped, err = remapMoveAfterSSHFSRemount(ctx, manifest, move, targetInfo, move.TargetPath)
		if err != nil {
			return inodeRemapped, fmt.Errorf("moved file did not retain its planned identity at %q: %w", move.TargetPath, err)
		}
		move, inodeRemapped = updated, inodeRemapped || remapped
	} else if errors.Is(sourceErr, os.ErrNotExist) && targetErr == nil && sameRecordedFile(targetInfo, move) {
		// Resume after a crash between rename and the database transaction.
	} else if errors.Is(sourceErr, os.ErrNotExist) && targetErr == nil {
		updated, remapped, err := remapMoveAfterSSHFSRemount(ctx, manifest, move, targetInfo, move.TargetPath)
		if err != nil {
			return false, fmt.Errorf("resume migration row %d: source=%v destination identity: %w", move.ID, sourceErr, err)
		}
		move, inodeRemapped = updated, inodeRemapped || remapped
	} else {
		return false, fmt.Errorf("resume migration row %d: source=%v destination=%v", move.ID, sourceErr, targetErr)
	}
	refs, err := decodeDatabasePathRefs(move.DBRefsJSON)
	if err != nil {
		return inodeRemapped, err
	}
	if err := updateDatabasePathRefs(ctx, live, refs, move.TargetPath); err != nil {
		if verifyDatabasePathRefs(ctx, live, refs, move.TargetPath) != nil {
			if originalErr := verifyOriginalDatabasePathRefs(ctx, live, refs); originalErr == nil {
				if restoreErr := restoreRecordedFile(move, move.SourcePath, move.TargetPath); restoreErr != nil {
					return inodeRemapped, fmt.Errorf("database path update failed (%v) and the archive could not be restored to its old path: %w", err, restoreErr)
				}
				return inodeRemapped, fmt.Errorf("database path update failed; the archive and old database paths were restored: %w", err)
			}
		}
		return inodeRemapped, fmt.Errorf("update database path for %q: %w", move.SourcePath, err)
	}
	_, err = manifest.ExecContext(ctx, `UPDATE file_moves SET state='moved',error='' WHERE move_id=?`, move.ID)
	if err != nil {
		return inodeRemapped, err
	}
	return inodeRemapped, nil
}

func remapMoveAfterSSHFSRemount(ctx context.Context, manifest *sql.DB, move fileMove, info os.FileInfo, path string) (fileMove, bool, error) {
	if sameRecordedFile(info, move) {
		return move, false, nil
	}
	// SSHFS can renumber inodes after a remount. Adopt the new inode only when
	// the regular file's device, size, and modification time still match.
	if !sameArchiveAfterRemount(info, move) {
		return move, false, fmt.Errorf("file identity changed (%s): %q", recordedFileMismatch(info, move), path)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return move, false, fmt.Errorf("filesystem identity unavailable for %q", path)
	}
	result, err := manifest.ExecContext(ctx, `UPDATE file_moves SET device=?,inode=? WHERE move_id=? AND state=? AND device=? AND inode=? AND size_bytes=? AND modified_ns=?`, uint64(stat.Dev), stat.Ino, move.ID, move.State, move.Device, move.Inode, move.Size, move.ModifiedNS)
	if err != nil {
		return move, false, fmt.Errorf("record SSHFS inode remap for %q: %w", path, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return move, false, err
	}
	if changed != 1 {
		return move, false, fmt.Errorf("migration metadata changed before recording SSHFS inode remap for %q", path)
	}
	move.Device = uint64(stat.Dev)
	move.Inode = stat.Ino
	return move, true, nil
}

func decodeDatabasePathRefs(encoded string) ([]databasePathReference, error) {
	var refs []databasePathReference
	if err := json.Unmarshal([]byte(encoded), &refs); err != nil {
		return nil, fmt.Errorf("decode database path references: %w", err)
	}
	if len(refs) == 0 {
		return nil, errors.New("migration row has no saved database path references")
	}
	for _, ref := range refs {
		if ref.Connector == "" || ref.MangaID == "" || ref.Path == "" {
			return nil, errors.New("migration row contains an incomplete database path reference")
		}
		if ref.Table == "downloaded_chapters" && ref.TitleKey == "" {
			return nil, errors.New("downloaded chapter reference is missing its title key")
		}
		if ref.Table == "chapters" && ref.ChapterID == "" {
			return nil, errors.New("chapter reference is missing its chapter ID")
		}
		if ref.Table != "downloaded_chapters" && ref.Table != "chapters" {
			return nil, fmt.Errorf("unsupported database path table %q", ref.Table)
		}
	}
	return refs, nil
}

func updateDatabasePathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, targetPath string) error {
	return rewriteDatabasePathRefs(ctx, db, refs, targetPath, false)
}

func restoreDatabasePathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, currentPath string) error {
	return rewriteDatabasePathRefs(ctx, db, refs, currentPath, true)
}

// reconcileAlreadyPathRefs updates any still-present database references for a
// file whose archive was already at its canonical path when the plan was made.
// Bookmark cleanup can remove a downloaded-chapter row after planning; that
// should not block the archive migration. Existing rows at an unexpected path
// remain a conflict and are never overwritten.
func reconcileAlreadyPathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, targetPath string) error {
	return rewriteExistingDatabasePathRefs(ctx, db, refs, targetPath, false)
}

func restoreAlreadyPathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, currentPath string) error {
	return rewriteExistingDatabasePathRefs(ctx, db, refs, currentPath, true)
}

func rewriteExistingDatabasePathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, path string, restore bool) error {
	if len(refs) == 0 {
		return errors.New("no database path references were supplied")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, ref := range refs {
		fromPath, toPath := ref.Path, path
		if restore {
			fromPath, toPath = path, ref.Path
		}
		current, err := databasePathForRef(ctx, tx, ref)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s path reference: %w", ref.Table, err)
		}
		if current == toPath {
			continue
		}
		if current != fromPath {
			return fmt.Errorf("database path reference changed unexpectedly in %s", ref.Table)
		}
		var result sql.Result
		switch ref.Table {
		case "downloaded_chapters":
			result, err = tx.ExecContext(ctx, `UPDATE downloaded_chapters SET download_path=? WHERE connector=? AND manga_id=? AND title_key=? AND download_path=?`, toPath, ref.Connector, ref.MangaID, ref.TitleKey, fromPath)
		case "chapters":
			result, err = tx.ExecContext(ctx, `UPDATE chapters SET download_path=? WHERE connector=? AND manga_id=? AND chapter_id=? AND language=? AND download_path=?`, toPath, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language, fromPath)
		default:
			return fmt.Errorf("unsupported database path table %q", ref.Table)
		}
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return fmt.Errorf("expected to update one %s path reference, updated %d", ref.Table, changed)
		}
	}
	return tx.Commit()
}

func rewriteDatabasePathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, path string, restore bool) error {
	if len(refs) == 0 {
		return errors.New("no database path references were supplied")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, ref := range refs {
		fromPath, toPath := ref.Path, path
		if restore {
			fromPath, toPath = path, ref.Path
		}
		var result sql.Result
		switch ref.Table {
		case "downloaded_chapters":
			result, err = tx.ExecContext(ctx, `UPDATE downloaded_chapters SET download_path=? WHERE connector=? AND manga_id=? AND title_key=? AND download_path=?`, toPath, ref.Connector, ref.MangaID, ref.TitleKey, fromPath)
		case "chapters":
			result, err = tx.ExecContext(ctx, `UPDATE chapters SET download_path=? WHERE connector=? AND manga_id=? AND chapter_id=? AND language=? AND download_path=?`, toPath, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language, fromPath)
		default:
			return fmt.Errorf("unsupported database path table %q", ref.Table)
		}
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed > 1 {
			return fmt.Errorf("database path reference matched %d rows in %s", changed, ref.Table)
		}
		if changed == 0 {
			current, err := databasePathForRef(ctx, tx, ref)
			if err != nil {
				return fmt.Errorf("verify %s path reference: %w", ref.Table, err)
			}
			if current != toPath {
				return fmt.Errorf("database path reference changed unexpectedly in %s", ref.Table)
			}
		}
	}
	return tx.Commit()
}

func databasePathForRef(ctx context.Context, tx *sql.Tx, ref databasePathReference) (string, error) {
	var path string
	var err error
	switch ref.Table {
	case "downloaded_chapters":
		err = tx.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, ref.Connector, ref.MangaID, ref.TitleKey).Scan(&path)
	case "chapters":
		err = tx.QueryRowContext(ctx, `SELECT download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language).Scan(&path)
	default:
		err = fmt.Errorf("unsupported database path table %q", ref.Table)
	}
	return path, err
}

func verifyOriginalDatabasePathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference) error {
	if len(refs) == 0 {
		return errors.New("migration row has no database path references")
	}
	for _, ref := range refs {
		var path string
		switch ref.Table {
		case "downloaded_chapters":
			if err := db.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, ref.Connector, ref.MangaID, ref.TitleKey).Scan(&path); err != nil {
				return err
			}
		case "chapters":
			if err := db.QueryRowContext(ctx, `SELECT download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language).Scan(&path); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported database path table %q", ref.Table)
		}
		if path != ref.Path {
			return fmt.Errorf("database path reference in %s points to an unexpected path", ref.Table)
		}
	}
	return nil
}

func restoreRecordedFile(move fileMove, sourcePath, targetPath string) error {
	sourceInfo, sourceErr := os.Lstat(sourcePath)
	targetInfo, targetErr := os.Lstat(targetPath)
	if sourceErr == nil && sameRecordedFile(sourceInfo, move) && errors.Is(targetErr, os.ErrNotExist) {
		return nil
	}
	if !errors.Is(sourceErr, os.ErrNotExist) || targetErr != nil || !sameRecordedFile(targetInfo, move) {
		return fmt.Errorf("archive identity changed while restoring %q", sourcePath)
	}
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o700); err != nil {
		return err
	}
	parentInfo, err := os.Stat(filepath.Dir(sourcePath))
	if err != nil {
		return err
	}
	parentStat, parentOK := parentInfo.Sys().(*syscall.Stat_t)
	targetStat, targetOK := targetInfo.Sys().(*syscall.Stat_t)
	if !parentOK || !targetOK || parentStat.Dev != targetStat.Dev {
		return errors.New("archive restore paths are not on the same filesystem")
	}
	return os.Rename(targetPath, sourcePath)
}

func restoreRecordedFileToTarget(move fileMove, sourcePath, targetPath string) error {
	return restoreRecordedFile(move, targetPath, sourcePath)
}

func verifyDatabasePathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, expectedPath string) error {
	if len(refs) == 0 {
		return errors.New("migration row has no database path references")
	}
	for _, ref := range refs {
		var path string
		switch ref.Table {
		case "downloaded_chapters":
			if err := db.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, ref.Connector, ref.MangaID, ref.TitleKey).Scan(&path); err != nil {
				return fmt.Errorf("read downloaded chapter reference: %w", err)
			}
		case "chapters":
			if err := db.QueryRowContext(ctx, `SELECT download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language).Scan(&path); err != nil {
				return fmt.Errorf("read chapter reference: %w", err)
			}
		default:
			return fmt.Errorf("unsupported database path table %q", ref.Table)
		}
		if path != expectedPath {
			return fmt.Errorf("database path reference in %s points to %q instead of %q", ref.Table, path, expectedPath)
		}
	}
	return nil
}

func verifyPlan(ctx context.Context, raw options) (migrationSummary, error) {
	started := time.Now()
	config, manifest, live, err := openMigration(ctx, raw, false)
	if err != nil {
		return migrationSummary{}, err
	}
	defer manifest.Close()
	defer live.Close()
	moves, err := listMoves(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	checker, err := newRootPathChecker(config.root)
	if err != nil {
		return migrationSummary{}, err
	}
	summary := migrationSummary{}
	var problems []string
	for _, move := range moves {
		switch move.State {
		case "blocked":
			summary.Blocked++
			problems = append(problems, fmt.Sprintf("%s: %s", move.SourcePath, move.Error))
			continue
		case "rolled_back":
			summary.RolledBack++
			problems = append(problems, fmt.Sprintf("%s is rolled back", move.SourcePath))
			continue
		case "already":
			summary.Already++
		case "moved":
			summary.Verified++
		case "verified":
			summary.Verified++
		default:
			summary.Planned++
			problems = append(problems, fmt.Sprintf("%s remains %s", move.SourcePath, move.State))
			continue
		}
		if !checker.contains(move.TargetPath) || !checker.contains(move.SourcePath) {
			problems = append(problems, fmt.Sprintf("migration path escapes the configured root: %s", move.TargetPath))
			continue
		}
		targetInfo, err := os.Lstat(move.TargetPath)
		if err != nil {
			problems = append(problems, fmt.Sprintf("inspect target %s: %v", move.TargetPath, err))
			continue
		}
		if !sameRecordedFile(targetInfo, move) {
			if sameArchiveAfterRemount(targetInfo, move) {
				// SSHFS can report a different inode after a remount. Apply-time
				// verification remains strict; here the file's stable metadata is
				// checked along with every recorded database reference.
				summary.InodeRemapped++
			} else {
				mismatch := recordedFileMismatch(targetInfo, move)
				problems = append(problems, fmt.Sprintf("target identity mismatch (%s): %s", mismatch, move.TargetPath))
				continue
			}
		}
		if move.SourcePath != move.TargetPath {
			if _, err := os.Lstat(move.SourcePath); err == nil {
				problems = append(problems, fmt.Sprintf("old path still exists: %s", move.SourcePath))
			} else if !errors.Is(err, os.ErrNotExist) {
				problems = append(problems, fmt.Sprintf("inspect old path %s: %v", move.SourcePath, err))
			}
		}
		refs, err := decodeDatabasePathRefs(move.DBRefsJSON)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s database references: %v", move.SourcePath, err))
			continue
		}
		verifyRefs := verifyDatabasePathRefs
		if move.State == "already" {
			verifyRefs = verifyExistingDatabasePathRefs
		}
		if err := verifyRefs(ctx, live, refs, move.TargetPath); err != nil {
			problems = append(problems, fmt.Sprintf("%s database references: %v", move.SourcePath, err))
			continue
		}
		// verifyDatabasePathRefs checked every recorded row against this exact
		// target path. Counting both path columns here would rescan the full
		// tables once per archive, turning verification quadratic on large
		// libraries without adding coverage.
	}
	if len(problems) == 0 {
		if err := verifyAllCanonicalPaths(ctx, live, config.root, checker); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) == 0 {
		if _, err := manifest.ExecContext(ctx, `UPDATE file_moves SET state='verified' WHERE state='moved'`); err != nil {
			return summary, err
		}
		if _, err := manifest.ExecContext(ctx, `UPDATE migration_meta SET state='verified',updated_at=? WHERE id=1`, time.Now().UTC().Unix()); err != nil {
			return summary, err
		}
	}
	summary.ElapsedMS = time.Since(started).Milliseconds()
	if len(problems) > 0 {
		if len(problems) > 10 {
			problems = append(problems[:10], fmt.Sprintf("... and %d additional path checks", len(problems)-10))
		}
		return summary, fmt.Errorf("title storage verification found %d issue(s): %s", len(problems), strings.Join(problems, "; "))
	}
	return summary, nil
}

func verifyRollbackPlan(ctx context.Context, raw options) (migrationSummary, error) {
	started := time.Now()
	config, manifest, live, err := openMigration(ctx, raw, false)
	if err != nil {
		return migrationSummary{}, err
	}
	defer manifest.Close()
	defer live.Close()
	moves, err := listMoves(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	checker, err := newRootPathChecker(config.root)
	if err != nil {
		return migrationSummary{}, err
	}
	summary := migrationSummary{}
	var problems []string
	for _, move := range moves {
		if move.State == "blocked" {
			summary.Blocked++
			continue
		}
		if move.State != "rolled_back" {
			problems = append(problems, fmt.Sprintf("%s remains %s", move.SourcePath, move.State))
			continue
		}
		summary.RolledBack++
		if !checker.contains(move.SourcePath) || !checker.contains(move.TargetPath) {
			problems = append(problems, fmt.Sprintf("rollback path escapes the configured root: %s", move.SourcePath))
			continue
		}
		if !sameRecordedPath(move.SourcePath, move) {
			problems = append(problems, fmt.Sprintf("original archive identity mismatch: %s", move.SourcePath))
			continue
		}
		if move.SourcePath != move.TargetPath {
			if _, err := os.Lstat(move.TargetPath); err == nil {
				problems = append(problems, fmt.Sprintf("canonical path remains after rollback: %s", move.TargetPath))
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				problems = append(problems, fmt.Sprintf("inspect canonical path %s: %v", move.TargetPath, err))
				continue
			}
		}
		refs, err := decodeDatabasePathRefs(move.DBRefsJSON)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s database references: %v", move.SourcePath, err))
			continue
		}
		if err := verifyOriginalDatabasePathRefs(ctx, live, refs); err != nil {
			problems = append(problems, fmt.Sprintf("%s database references: %v", move.SourcePath, err))
		}
	}
	if len(problems) == 0 {
		if _, err := manifest.ExecContext(ctx, `UPDATE migration_meta SET state='rollback_verified',updated_at=? WHERE id=1`, time.Now().UTC().Unix()); err != nil {
			return summary, err
		}
	}
	summary.ElapsedMS = time.Since(started).Milliseconds()
	if len(problems) > 0 {
		if len(problems) > 10 {
			problems = append(problems[:10], fmt.Sprintf("... and %d additional path checks", len(problems)-10))
		}
		return summary, fmt.Errorf("title storage rollback verification found %d issue(s): %s", len(problems), strings.Join(problems, "; "))
	}
	return summary, nil
}

func verifyAllCanonicalPaths(ctx context.Context, db *sql.DB, root string, checker *rootPathChecker) error {
	sourcesByTitle, err := canonicalTitleSources(ctx, db)
	if err != nil {
		return err
	}
	directoriesByTitleLanguage := make(map[string][]string)
	directoriesFor := func(titleID, language string) []string {
		language = canonicalPathLanguage("", language)
		key := titleID + "\x00" + language
		if directories, ok := directoriesByTitleLanguage[key]; ok {
			return directories
		}
		directories := canonicalTitleSourceDirectories(root, sourcesByTitle[titleID], language)
		directoriesByTitleLanguage[key] = directories
		return directories
	}
	rows, err := db.QueryContext(ctx, `SELECT d.connector,d.manga_id,d.download_path,t.directory_name,d.title_key,
ts.title_id,
COALESCE((SELECT c.language FROM chapters c WHERE c.connector=d.connector AND c.manga_id=d.manga_id AND c.download_path=d.download_path AND c.language<>'' ORDER BY c.updated_at DESC LIMIT 1),'')
FROM downloaded_chapters d JOIN canonical_title_sources ts ON ts.connector=d.connector AND ts.manga_id=d.manga_id JOIN canonical_titles t ON t.title_id=ts.title_id
WHERE d.download_path<>'' ORDER BY d.connector,d.manga_id,d.title_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var connector, mangaID, storedPath, directoryName, titleKey, titleID, language string
		if err := rows.Scan(&connector, &mangaID, &storedPath, &directoryName, &titleKey, &titleID, &language); err != nil {
			return err
		}
		allowedDirs := directoriesFor(titleID, canonicalPathLanguage(titleKey, language))
		if err := verifyCanonicalPath(root, checker, connector, mangaID, storedPath, directoryName, titleKey, language, allowedDirs...); err != nil {
			return canonicalPathReferenceError("downloaded_chapters", connector, mangaID, titleKey, language, err)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	chapterRows, err := db.QueryContext(ctx, `SELECT c.connector,c.manga_id,c.chapter_id,c.download_path,t.directory_name,c.title,c.language,ts.title_id
FROM chapters c JOIN canonical_title_sources ts ON ts.connector=c.connector AND ts.manga_id=c.manga_id JOIN canonical_titles t ON t.title_id=ts.title_id
WHERE c.download_path<>'' ORDER BY c.connector,c.manga_id,c.chapter_id,c.language`)
	if err != nil {
		return err
	}
	defer chapterRows.Close()
	for chapterRows.Next() {
		var connector, mangaID, chapterID, storedPath, directoryName, title, language, titleID string
		if err := chapterRows.Scan(&connector, &mangaID, &chapterID, &storedPath, &directoryName, &title, &language, &titleID); err != nil {
			return err
		}
		allowedDirs := directoriesFor(titleID, language)
		if err := verifyCanonicalPath(root, checker, connector, mangaID, storedPath, directoryName, "", language, allowedDirs...); err != nil {
			return canonicalPathReferenceError("chapters", connector, mangaID, chapterID, language, err)
		}
	}
	return chapterRows.Err()
}

func canonicalPathReferenceError(table, connector, mangaID, key, language string, cause error) error {
	if table == "downloaded_chapters" {
		return fmt.Errorf("%s connector=%q mangaId=%q titleKey=%q language=%q: %w", table, connector, mangaID, key, language, cause)
	}
	return fmt.Errorf("%s connector=%q mangaId=%q chapterId=%q language=%q: %w", table, connector, mangaID, key, language, cause)
}

type canonicalTitleSource struct {
	connector     string
	mangaID       string
	directoryName string
}

func canonicalTitleSources(ctx context.Context, db *sql.DB) (map[string][]canonicalTitleSource, error) {
	rows, err := db.QueryContext(ctx, `SELECT ts.title_id,ts.connector,ts.manga_id,t.directory_name
FROM canonical_title_sources ts JOIN canonical_titles t ON t.title_id=ts.title_id
ORDER BY ts.title_id,ts.connector,ts.manga_id`)
	if err != nil {
		return nil, fmt.Errorf("read canonical sources for path verification: %w", err)
	}
	defer rows.Close()
	result := make(map[string][]canonicalTitleSource)
	for rows.Next() {
		var titleID string
		var source canonicalTitleSource
		if err := rows.Scan(&titleID, &source.connector, &source.mangaID, &source.directoryName); err != nil {
			return nil, err
		}
		result[titleID] = append(result[titleID], source)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func canonicalTitleSourceDirectories(root string, sources []canonicalTitleSource, language string) []string {
	language = canonicalPathLanguage("", language)
	directories := make([]string, 0, len(sources))
	seen := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		directory := domain.CanonicalTitleSourceDirectory(root, source.directoryName, source.connector, source.mangaID, language)
		if _, exists := seen[directory]; exists {
			continue
		}
		seen[directory] = struct{}{}
		directories = append(directories, directory)
	}
	return directories
}

func verifyCanonicalPath(root string, checker *rootPathChecker, connector, mangaID, storedPath, directoryName, titleKey, language string, allowedDirs ...string) error {
	path := storedPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	language = canonicalPathLanguage(titleKey, language)
	if len(allowedDirs) == 0 {
		allowedDirs = []string{domain.CanonicalTitleSourceDirectory(root, directoryName, connector, mangaID, language)}
	}
	if !canonicalArchiveDirectoryAllowed(path, allowedDirs) {
		return fmt.Errorf("database path is outside the canonical title layout for %s/%s: %s", connector, mangaID, storedPath)
	}
	if !checker.contains(path) {
		return fmt.Errorf("database path escapes the configured downloads root: %s", storedPath)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("canonical archive is missing or not a regular file: %s", path)
	}
	return nil
}

func verifyExistingDatabasePathRefs(ctx context.Context, db *sql.DB, refs []databasePathReference, expectedPath string) error {
	if len(refs) == 0 {
		return errors.New("migration row has no database path references")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, ref := range refs {
		path, err := databasePathForRef(ctx, tx, ref)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s path reference: %w", ref.Table, err)
		}
		if path != expectedPath {
			return fmt.Errorf("database path reference in %s points to %q instead of %q", ref.Table, path, expectedPath)
		}
	}
	return tx.Commit()
}

func canonicalPathLanguage(titleKey, language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	if language == "" {
		if _, suffix, found := strings.Cut(strings.ToLower(titleKey), " lang "); found {
			language = strings.TrimSpace(suffix)
		}
	}
	if language == "" {
		return "unknown"
	}
	return language
}

func canonicalArchiveDirectoryAllowed(path string, allowedDirs []string) bool {
	actualDir := filepath.Clean(filepath.Dir(path))
	for _, allowedDir := range allowedDirs {
		allowedDir = filepath.Clean(allowedDir)
		if actualDir == allowedDir {
			return true
		}
		relative, err := filepath.Rel(allowedDir, actualDir)
		if err != nil || filepath.IsAbs(relative) || relative == "." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		parts := strings.Split(relative, string(filepath.Separator))
		if len(parts) == 2 && parts[0] == "_variants" && parts[1] != "" {
			return true
		}
	}
	return false
}

func rollbackPlan(ctx context.Context, raw options) (migrationSummary, error) {
	started := time.Now()
	config, manifest, live, err := openMigration(ctx, raw, true)
	if err != nil {
		return migrationSummary{}, err
	}
	defer manifest.Close()
	defer live.Close()
	moves, err := listMoves(ctx, manifest)
	if err != nil {
		return migrationSummary{}, err
	}
	checker, err := newRootPathChecker(config.root)
	if err != nil {
		return migrationSummary{}, err
	}
	summary := migrationSummary{}
	for _, move := range moves {
		if move.State == "blocked" {
			summary.Blocked++
			continue
		}
		if move.State == "rolled_back" {
			summary.RolledBack++
			continue
		}
		if move.State == "planned" {
			if _, err := manifest.ExecContext(ctx, `UPDATE file_moves SET state='rolled_back',error='' WHERE move_id=?`, move.ID); err != nil {
				return summary, err
			}
			summary.RolledBack++
			continue
		}
		refs, err := decodeDatabasePathRefs(move.DBRefsJSON)
		if err != nil {
			return summary, err
		}
		if move.State == "already" {
			if !checker.contains(move.TargetPath) {
				return summary, fmt.Errorf("rollback row %d escapes the configured root", move.ID)
			}
			if err := restoreAlreadyPathRefs(ctx, live, refs, move.TargetPath); err != nil {
				if verifyOriginalDatabasePathRefs(ctx, live, refs) != nil {
					return summary, fmt.Errorf("restore database path for already-canonical file %q: %w", move.SourcePath, err)
				}
			}
			if _, err := manifest.ExecContext(ctx, `UPDATE file_moves SET state='rolled_back',error='' WHERE move_id=?`, move.ID); err != nil {
				return summary, err
			}
			summary.RolledBack++
			continue
		}
		oldFilesystemPath := move.SourcePath
		if !checker.contains(oldFilesystemPath) || !checker.contains(move.TargetPath) {
			return summary, fmt.Errorf("rollback row %d escapes the configured root", move.ID)
		}
		targetInfo, targetErr := os.Lstat(move.TargetPath)
		oldInfo, oldErr := os.Lstat(oldFilesystemPath)
		if targetErr == nil {
			if !sameRecordedFile(targetInfo, move) {
				return summary, fmt.Errorf("rollback target changed since migration: %s", move.TargetPath)
			}
			if oldErr == nil {
				return summary, fmt.Errorf("rollback source path already exists: %s", oldFilesystemPath)
			}
			if !errors.Is(oldErr, os.ErrNotExist) {
				return summary, oldErr
			}
			if err := os.MkdirAll(filepath.Dir(oldFilesystemPath), 0o700); err != nil {
				return summary, err
			}
			parentInfo, err := os.Stat(filepath.Dir(oldFilesystemPath))
			if err != nil {
				return summary, err
			}
			parentStat, parentOK := parentInfo.Sys().(*syscall.Stat_t)
			targetStat, targetOK := targetInfo.Sys().(*syscall.Stat_t)
			if !parentOK || !targetOK || parentStat.Dev != targetStat.Dev {
				return summary, fmt.Errorf("rollback paths are not on the same filesystem: %s", move.TargetPath)
			}
			if err := os.Rename(move.TargetPath, oldFilesystemPath); err != nil {
				return summary, err
			}
		} else if errors.Is(targetErr, os.ErrNotExist) && oldErr == nil && sameRecordedFile(oldInfo, move) {
			// Resume after a crash between moving the archive back and changing SQL.
		} else {
			return summary, fmt.Errorf("resume rollback row %d: target=%v source=%v", move.ID, targetErr, oldErr)
		}
		if err := restoreDatabasePathRefs(ctx, live, refs, move.TargetPath); err != nil {
			if verifyOriginalDatabasePathRefs(ctx, live, refs) != nil {
				if verifyDatabasePathRefs(ctx, live, refs, move.TargetPath) == nil {
					if restoreErr := restoreRecordedFileToTarget(move, oldFilesystemPath, move.TargetPath); restoreErr != nil {
						return summary, fmt.Errorf("database rollback failed (%v) and the archive could not be restored to its canonical path: %w", err, restoreErr)
					}
				}
				return summary, fmt.Errorf("restore database path for %q: %w", move.SourcePath, err)
			}
		}
		if _, err := manifest.ExecContext(ctx, `UPDATE file_moves SET state='rolled_back',error='' WHERE move_id=?`, move.ID); err != nil {
			return summary, err
		}
		summary.RolledBack++
	}
	if _, err := manifest.ExecContext(ctx, `UPDATE migration_meta SET state='rolled_back',updated_at=? WHERE id=1`, time.Now().UTC().Unix()); err != nil {
		return summary, err
	}
	summary.ElapsedMS = time.Since(started).Milliseconds()
	return summary, nil
}

func migrationState(ctx context.Context, manifest *sql.DB) (string, error) {
	var state string
	err := manifest.QueryRowContext(ctx, `SELECT state FROM migration_meta WHERE id=1`).Scan(&state)
	if err != nil {
		return "", fmt.Errorf("read migration state: %w", err)
	}
	return state, nil
}

func openMigration(ctx context.Context, raw options, writable bool) (options, *sql.DB, *sql.DB, error) {
	config, err := validateOptions(raw)
	if err != nil {
		return config, nil, nil, err
	}
	manifest, err := openManifest(config.manifest)
	if err != nil {
		return config, nil, nil, fmt.Errorf("open migration manifest: %w", err)
	}
	var plannedDatabase, plannedRoot string
	if err := manifest.QueryRowContext(ctx, `SELECT database_path,download_root FROM migration_meta WHERE id=1`).Scan(&plannedDatabase, &plannedRoot); err != nil {
		_ = manifest.Close()
		return config, nil, nil, fmt.Errorf("read manifest metadata: %w", err)
	}
	if plannedDatabase != config.database || plannedRoot != config.root {
		_ = manifest.Close()
		return config, nil, nil, errors.New("manifest database or download root does not match the requested paths")
	}
	var live *sql.DB
	if writable {
		live, err = sql.Open("sqlite", config.database)
	} else {
		live, err = openReadOnlySQLite(config.database)
	}
	if err != nil {
		_ = manifest.Close()
		return config, nil, nil, err
	}
	live.SetMaxOpenConns(1)
	if err := live.PingContext(ctx); err != nil {
		_ = manifest.Close()
		_ = live.Close()
		return config, nil, nil, err
	}
	return config, manifest, live, nil
}

func listMoves(ctx context.Context, db *sql.DB) ([]fileMove, error) {
	rows, err := db.QueryContext(ctx, `SELECT move_id,connector,manga_id,title_key,title,language,directory_name,database_refs_json,source_path,target_path,device,inode,size_bytes,modified_ns,state,error FROM file_moves ORDER BY move_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	moves := make([]fileMove, 0)
	for rows.Next() {
		var move fileMove
		if err := rows.Scan(&move.ID, &move.Connector, &move.MangaID, &move.TitleKey, &move.Title, &move.Language, &move.DirectoryName, &move.DBRefsJSON, &move.SourcePath, &move.TargetPath, &move.Device, &move.Inode, &move.Size, &move.ModifiedNS, &move.State, &move.Error); err != nil {
			return nil, err
		}
		moves = append(moves, move)
	}
	return moves, rows.Err()
}

func recordedFileMismatch(info os.FileInfo, move fileMove) string {
	if info == nil {
		return "file information unavailable"
	}
	var mismatches []string
	if !info.Mode().IsRegular() {
		mismatches = append(mismatches, fmt.Sprintf("mode expected=regular actual=%s", info.Mode().Type()))
	}
	if actual := info.Size(); actual != move.Size {
		mismatches = append(mismatches, fmt.Sprintf("size expected=%d actual=%d", move.Size, actual))
	}
	if actual := info.ModTime().UnixNano(); actual != move.ModifiedNS {
		mismatches = append(mismatches, fmt.Sprintf("mtime_ns expected=%d actual=%d", move.ModifiedNS, actual))
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		mismatches = append(mismatches, "filesystem identity unavailable")
	} else {
		if actual := uint64(stat.Dev); actual != move.Device {
			mismatches = append(mismatches, fmt.Sprintf("device expected=%d actual=%d", move.Device, actual))
		}
		if actual := stat.Ino; actual != move.Inode {
			mismatches = append(mismatches, fmt.Sprintf("inode expected=%d actual=%d", move.Inode, actual))
		}
	}
	return strings.Join(mismatches, ", ")
}

func sameRecordedFile(info os.FileInfo, move fileMove) bool {
	return recordedFileMismatch(info, move) == ""
}

func sameArchiveAfterRemount(info os.FileInfo, move fileMove) bool {
	if info == nil || !info.Mode().IsRegular() || info.Size() != move.Size || info.ModTime().UnixNano() != move.ModifiedNS {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint64(stat.Dev) == move.Device
}

func sameRecordedPath(path string, move fileMove) bool {
	info, err := os.Lstat(path)
	return err == nil && sameRecordedFile(info, move)
}
