package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

const (
	inventoryPlanVersion   = 1
	inventorySchemaVersion = 2
	maxInventoryImageBytes = 80 << 20
	nearAdHashDistance     = 6
)

type inventoryOptions struct {
	DatabasePath  string
	InventoryPath string
	Root          string
	PlanPath      string
	ExcludeTitle  string
	IncludePath   string
	Limit         int
	ProgressEvery int
	Workers       int
}

type inventorySummary struct {
	ArchivesProcessed       int `json:"archivesProcessed"`
	ArchivesSkipped         int `json:"archivesSkipped"`
	ArchivesWithErrors      int `json:"archivesWithErrors"`
	ExactConfirmedMatches   int `json:"exactConfirmedMatches"`
	NearConfirmedCandidates int `json:"nearConfirmedCandidates"`
	RepeatedFirstPageGroups int `json:"repeatedFirstPageGroups"`
}

type inventoryPlanSummary struct {
	ArchivesIndexed         int `json:"archivesIndexed"`
	ArchivesWithErrors      int `json:"archivesWithErrors"`
	ExactConfirmedMatches   int `json:"exactConfirmedMatches"`
	NearConfirmedCandidates int `json:"nearConfirmedCandidates"`
	RepeatedFirstPageGroups int `json:"repeatedFirstPageGroups"`
}

type inventoryPlan struct {
	Version                  int                      `json:"version"`
	Root                     string                   `json:"root"`
	IncludedPath             string                   `json:"includedPath,omitempty"`
	GeneratedAt              time.Time                `json:"generatedAt"`
	Complete                 bool                     `json:"complete"`
	ConfirmedAdCatalogSHA256 string                   `json:"confirmedAdCatalogSha256"`
	ExcludedTitles           []string                 `json:"excludedTitles"`
	Summary                  inventoryPlanSummary     `json:"summary"`
	ExactConfirmedMatches    []inventoryOccurrence    `json:"exactConfirmedMatches"`
	NearConfirmedCandidates  []inventoryOccurrence    `json:"nearConfirmedCandidates"`
	RepeatedFirstPages       []repeatedFirstPageGroup `json:"repeatedFirstPages"`
	ArchiveErrors            []inventoryArchiveError  `json:"archiveErrors"`
}

type inventoryOccurrence struct {
	ArchivePath        string `json:"archivePath"`
	ArchiveSize        int64  `json:"archiveSize"`
	ArchiveModTimeNS   int64  `json:"archiveModTimeNs"`
	EntryIndex         int    `json:"entryIndex"`
	EntryName          string `json:"entryName"`
	EntryCRC32         uint32 `json:"entryCrc32"`
	EntrySize          int64  `json:"entrySize"`
	SHA256             string `json:"sha256"`
	PerceptualHash     string `json:"perceptualHash,omitempty"`
	Width              int    `json:"width,omitempty"`
	Height             int    `json:"height,omitempty"`
	Format             string `json:"format,omitempty"`
	FirstPage          bool   `json:"firstPage,omitempty"`
	LastPage           bool   `json:"lastPage,omitempty"`
	ConfirmedAdSHA256  string `json:"confirmedAdSha256,omitempty"`
	ConfirmedAdCopy    string `json:"confirmedAdCopy,omitempty"`
	ConfirmedAdSummary string `json:"confirmedAdSummary,omitempty"`
	PerceptualDistance int    `json:"perceptualDistance,omitempty"`
}

type repeatedFirstPageGroup struct {
	MatchType      string                `json:"matchType"`
	SHA256         string                `json:"sha256,omitempty"`
	PerceptualHash string                `json:"perceptualHash,omitempty"`
	Count          int                   `json:"count"`
	Occurrences    []inventoryOccurrence `json:"occurrences"`
}

type inventoryArchiveError struct {
	ArchivePath string `json:"archivePath"`
	Error       string `json:"error"`
}

type archiveOccurrence struct {
	EntryIndex        int
	EntryName         string
	EntryCRC32        uint32
	EntrySize         int64
	SHA256            string
	PerceptualHash    string
	Width             int
	Height            int
	Format            string
	FirstPage         bool
	LastPage          bool
	ConfirmedAdSHA256 string
}

type archiveScanResult struct {
	Status       string
	Error        string
	ImageMatches []archiveOccurrence
}

type archiveScanJob struct {
	Path     string
	Relative string
	Size     int64
	MtimeNS  int64
}

type archiveScanOutcome struct {
	Job    archiveScanJob
	Result archiveScanResult
}

type inventoryDB struct {
	db *sql.DB
}

func main() {
	mode := flag.String("mode", "scan", "scan or report")
	database := flag.String("database", "", "HakuNeko SQLite database (read-only source for confirmed ad signatures)")
	inventory := flag.String("inventory", "", "persistent resumable inventory SQLite database")
	root := flag.String("root", "", "Manga download root")
	includePath := flag.String("include-path", "", "scan only this root-relative directory or archive path")
	plan := flag.String("plan", "", "JSON review plan output")
	excludeTitle := flag.String("exclude-title", "", "comma-separated title directory names to exclude, without opening their archives")
	limit := flag.Int("limit", 0, "maximum archives to visit (0 means no limit)")
	progressEvery := flag.Int("progress-every", 250, "print progress after this many archives (0 disables progress output)")
	workers := flag.Int("workers", 4, "bounded archive scanning workers (1-16)")
	flag.Parse()

	opts := inventoryOptions{
		DatabasePath: *database, InventoryPath: *inventory, Root: *root,
		PlanPath: *plan, ExcludeTitle: *excludeTitle, IncludePath: *includePath,
		Limit: *limit, ProgressEvery: *progressEvery, Workers: *workers,
	}
	var err error
	switch strings.ToLower(strings.TrimSpace(*mode)) {
	case "scan":
		var summary inventorySummary
		summary, err = runInventory(context.Background(), opts)
		if err == nil {
			printInventorySummary(summary)
		}
	case "report":
		var plan inventoryPlan
		plan, err = writeInventoryPlan(context.Background(), opts)
		if err == nil {
			fmt.Printf("wrote %s: %d exact matches, %d perceptual candidates, %d repeated first-page groups, %d archive errors\n",
				opts.PlanPath, plan.Summary.ExactConfirmedMatches, plan.Summary.NearConfirmedCandidates,
				plan.Summary.RepeatedFirstPageGroups, plan.Summary.ArchivesWithErrors)
		}
	default:
		err = fmt.Errorf("unsupported mode %q (want scan or report)", *mode)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runInventory(ctx context.Context, opts inventoryOptions) (inventorySummary, error) {
	if err := validateInventoryOptions(opts, true); err != nil {
		return inventorySummary{}, err
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return inventorySummary{}, fmt.Errorf("resolve manga root: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return inventorySummary{}, fmt.Errorf("resolve manga root symlinks: %w", err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		if err == nil {
			err = errors.New("path is not a directory")
		}
		return inventorySummary{}, fmt.Errorf("inspect manga root: %w", err)
	}
	includePath, err := normalizeInventoryIncludePath(opts.IncludePath)
	if err != nil {
		return inventorySummary{}, err
	}
	if includePath != "" {
		scopePath := filepath.Join(root, filepath.FromSlash(includePath))
		info, err := os.Lstat(scopePath)
		if err != nil {
			return inventorySummary{}, fmt.Errorf("inspect included archive path: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			return inventorySummary{}, errors.New("included path must be a regular file or directory, not a symlink or special file")
		}
	}

	knownAds, err := loadConfirmedAds(ctx, opts.DatabasePath, root)
	if err != nil {
		return inventorySummary{}, err
	}
	if len(knownAds) == 0 {
		return inventorySummary{}, errors.New("no confirmed ad signatures with verified preserved copies are available")
	}
	bySize := make(map[int64]map[string]model.AdImageSignature)
	for _, ad := range knownAds {
		if bySize[ad.ByteSize] == nil {
			bySize[ad.ByteSize] = make(map[string]model.AdImageSignature)
		}
		bySize[ad.ByteSize][ad.SHA256] = ad
	}

	store, err := openInventoryDB(opts.InventoryPath)
	if err != nil {
		return inventorySummary{}, err
	}
	defer store.db.Close()
	excluded := parseExcludedTitles(opts.ExcludeTitle)
	adFingerprint := confirmedAdFingerprint(knownAds)
	if err := store.startRun(ctx, root, excluded, includePath, adFingerprint); err != nil {
		return inventorySummary{}, err
	}
	pendingPlan, err := buildInventoryPlan(ctx, store.db, root, excluded, includePath, knownAds)
	if err != nil {
		return inventorySummary{}, err
	}
	if err := writePlan(opts.PlanPath, pendingPlan); err != nil {
		return inventorySummary{}, err
	}

	started := time.Now()
	var summary inventorySummary
	var archiveLimitReached bool
	var visited int
	workers := opts.Workers
	jobs := make(chan archiveScanJob, workers*2)
	results := make(chan archiveScanOutcome, workers*2)
	var workerGroup sync.WaitGroup
	workerGroup.Add(workers)
	for worker := 0; worker < workers; worker++ {
		go func() {
			defer workerGroup.Done()
			for job := range jobs {
				results <- archiveScanOutcome{Job: job, Result: scanArchive(job.Path, bySize)}
			}
		}()
	}
	inFlight := 0
	var saveError error
	nextProgress := opts.ProgressEvery
	consumeOne := func() error {
		outcome, ok := <-results
		if !ok {
			return errors.New("archive scanner result channel closed before all work completed")
		}
		inFlight--
		if saveError != nil {
			return nil
		}
		if err := store.saveArchive(ctx, outcome.Job.Relative, outcome.Job.Size, outcome.Job.MtimeNS, outcome.Result); err != nil {
			saveError = err
			return err
		}
		summary.ArchivesProcessed++
		if outcome.Result.Status == "error" {
			summary.ArchivesWithErrors++
		}
		processed := summary.ArchivesProcessed + summary.ArchivesSkipped
		if opts.ProgressEvery > 0 && processed >= nextProgress {
			fmt.Fprintf(os.Stderr, "ad inventory: visited=%d processed=%d unchanged=%d errors=%d elapsed=%s\n",
				visited, summary.ArchivesProcessed, summary.ArchivesSkipped, summary.ArchivesWithErrors, time.Since(started).Round(time.Second))
			nextProgress += opts.ProgressEvery
		}
		return nil
	}
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walk manga root at %q: %w", path, walkErr)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("make relative archive path: %w", err)
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() {
			if path != root && strings.EqualFold(entry.Name(), "_ads") {
				return filepath.SkipDir
			}
			if !directoryInInventoryScope(relative, includePath) {
				return filepath.SkipDir
			}
			return nil
		}
		if !pathInInventoryScope(relative, includePath) || entry.Type()&os.ModeSymlink != 0 || !isImageArchivePath(path) {
			return nil
		}
		if opts.Limit > 0 && visited >= opts.Limit {
			archiveLimitReached = true
			return filepath.SkipAll
		}
		visited++
		if err := store.notePresent(ctx, relative); err != nil {
			return err
		}
		if titleExcluded(relative, excluded) {
			if err := store.deleteArchive(ctx, relative); err != nil {
				return err
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat archive %q: %w", relative, err)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		unchanged, err := store.isUnchanged(ctx, relative, info.Size(), info.ModTime().UnixNano())
		if err != nil {
			return err
		}
		if unchanged {
			summary.ArchivesSkipped++
			processed := summary.ArchivesProcessed + summary.ArchivesSkipped
			if opts.ProgressEvery > 0 && processed >= nextProgress {
				fmt.Fprintf(os.Stderr, "ad inventory: visited=%d processed=%d unchanged=%d errors=%d elapsed=%s\n",
					visited, summary.ArchivesProcessed, summary.ArchivesSkipped, summary.ArchivesWithErrors, time.Since(started).Round(time.Second))
				nextProgress += opts.ProgressEvery
			}
		} else {
			if err := store.markArchiveStale(ctx, relative); err != nil {
				return err
			}
			if inFlight >= workers*2 {
				if err := consumeOne(); err != nil {
					return err
				}
			}
			jobs <- archiveScanJob{Path: path, Relative: relative, Size: info.Size(), MtimeNS: info.ModTime().UnixNano()}
			inFlight++
		}
		return nil
	})
	close(jobs)
	for inFlight > 0 {
		if consumeErr := consumeOne(); err == nil && consumeErr != nil {
			err = consumeErr
		}
	}
	workerGroup.Wait()
	close(results)
	if err == nil && saveError != nil {
		err = saveError
	}
	if err != nil {
		return summary, err
	}
	if !archiveLimitReached {
		if err := store.removeMissingArchives(ctx); err != nil {
			return summary, err
		}
	}
	if err := store.finishRun(ctx, !archiveLimitReached); err != nil {
		return summary, err
	}
	plan, err := buildInventoryPlan(ctx, store.db, root, excluded, includePath, knownAds)
	if err != nil {
		return summary, err
	}
	if err := writePlan(opts.PlanPath, plan); err != nil {
		return summary, err
	}
	summary.ExactConfirmedMatches = plan.Summary.ExactConfirmedMatches
	summary.NearConfirmedCandidates = plan.Summary.NearConfirmedCandidates
	summary.RepeatedFirstPageGroups = plan.Summary.RepeatedFirstPageGroups
	summary.ArchivesWithErrors = plan.Summary.ArchivesWithErrors
	fmt.Fprintf(os.Stderr, "ad inventory finished: complete=%t elapsed=%s\n", plan.Complete, time.Since(started).Round(time.Second))
	return summary, nil
}

func validateInventoryOptions(opts inventoryOptions, requireDatabase bool) error {
	if requireDatabase && strings.TrimSpace(opts.DatabasePath) == "" {
		return errors.New("--database is required for a scan")
	}
	if strings.TrimSpace(opts.InventoryPath) == "" || strings.TrimSpace(opts.Root) == "" || strings.TrimSpace(opts.PlanPath) == "" {
		return errors.New("--inventory, --root, and --plan are required")
	}
	if opts.Limit < 0 || opts.ProgressEvery < 0 || opts.Workers < 1 || opts.Workers > 16 {
		return errors.New("--limit and --progress-every cannot be negative; --workers must be 1-16")
	}
	if _, err := normalizeInventoryIncludePath(opts.IncludePath); err != nil {
		return err
	}
	return nil
}

func normalizeInventoryIncludePath(includePath string) (string, error) {
	includePath = strings.TrimSpace(includePath)
	if includePath == "" {
		return "", nil
	}
	if filepath.IsAbs(includePath) {
		return "", errors.New("--include-path must be relative to --root")
	}
	for _, component := range strings.Split(filepath.ToSlash(includePath), "/") {
		if component == ".." {
			return "", errors.New("--include-path must stay inside --root")
		}
	}
	cleaned := filepath.Clean(includePath)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", errors.New("--include-path must stay inside --root")
	}
	return filepath.ToSlash(cleaned), nil
}

func directoryInInventoryScope(relative, includedPath string) bool {
	if includedPath == "" || relative == "." || relative == includedPath {
		return true
	}
	return strings.HasPrefix(relative, includedPath+"/") || strings.HasPrefix(includedPath, relative+"/")
}

func pathInInventoryScope(relative, includedPath string) bool {
	return includedPath == "" || relative == includedPath || strings.HasPrefix(relative, includedPath+"/")
}

func loadConfirmedAds(ctx context.Context, databasePath, mangaRoot string) ([]model.AdImageSignature, error) {
	store, err := model.OpenExisting(databasePath)
	if err != nil {
		return nil, fmt.Errorf("open library database without migrations: %w", err)
	}
	defer store.Close()
	ads, err := store.ListAdImageSignatures(ctx, "confirmed-ad")
	if err != nil {
		return nil, err
	}
	adsDirectory := filepath.Join(mangaRoot, "_ads")
	verified := make([]model.AdImageSignature, 0, len(ads))
	for _, ad := range ads {
		name := filepath.Base(filepath.Clean(ad.CopyPath))
		if name == "." || name == string(filepath.Separator) || name != ad.CopyPath {
			return nil, fmt.Errorf("confirmed ad %s has an unsafe preserved-copy path", ad.SHA256)
		}
		path := filepath.Join(adsDirectory, name)
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("confirmed ad %s preserved copy is unavailable: %w", ad.SHA256, err)
		}
		if !info.Mode().IsRegular() || info.Size() != ad.ByteSize {
			return nil, fmt.Errorf("confirmed ad %s preserved copy size does not match its signature", ad.SHA256)
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("open confirmed ad copy: %w", err)
		}
		hash := sha256.New()
		_, readErr := io.Copy(hash, io.LimitReader(file, maxInventoryImageBytes+1))
		closeErr := file.Close()
		if readErr != nil {
			return nil, fmt.Errorf("hash confirmed ad copy: %w", readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close confirmed ad copy: %w", closeErr)
		}
		if hex.EncodeToString(hash.Sum(nil)) != ad.SHA256 {
			return nil, fmt.Errorf("confirmed ad %s preserved copy hash does not match", ad.SHA256)
		}
		verified = append(verified, ad)
	}
	return verified, nil
}

func openInventoryDB(path string) (*inventoryDB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create inventory directory: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open inventory database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure inventory database: %w", err)
	}
	const schema = `
CREATE TABLE IF NOT EXISTS inventory_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS archives (
  archive_path TEXT PRIMARY KEY,
  byte_size INTEGER NOT NULL,
  mtime_ns INTEGER NOT NULL,
  status TEXT NOT NULL,
  error TEXT NOT NULL DEFAULT '',
  scanned_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS image_occurrences (
  archive_path TEXT NOT NULL,
  entry_index INTEGER NOT NULL,
  entry_name TEXT NOT NULL,
  entry_crc32 INTEGER NOT NULL,
  entry_size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  perceptual_hash TEXT NOT NULL DEFAULT '',
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0,
  format TEXT NOT NULL DEFAULT '',
  first_page INTEGER NOT NULL DEFAULT 0,
  last_page INTEGER NOT NULL DEFAULT 0,
  confirmed_ad_sha256 TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (archive_path, entry_index),
  FOREIGN KEY (archive_path) REFERENCES archives(archive_path) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_inventory_occurrences_first_sha ON image_occurrences(first_page,sha256);
CREATE INDEX IF NOT EXISTS idx_inventory_occurrences_ad_sha ON image_occurrences(confirmed_ad_sha256);
CREATE TABLE IF NOT EXISTS present_archives (
  archive_path TEXT PRIMARY KEY
);`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create inventory schema: %w", err)
	}
	if err := ensureInventoryColumn(db, "last_page", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate inventory schema: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("protect inventory database: %w", err)
	}
	return &inventoryDB{db: db}, nil
}

func ensureInventoryColumn(db *sql.DB, name, definition string) error {
	rows, err := db.Query(`PRAGMA table_info(image_occurrences)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var columnName, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &columnName, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return err
		}
		if columnName == name {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE image_occurrences ADD COLUMN ` + name + ` ` + definition)
	return err
}

func (s *inventoryDB) startRun(ctx context.Context, root string, excluded []string, includedPath, adFingerprint string) error {
	previousRoot := ""
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='root'`).Scan(&previousRoot); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	previousIncludedPath := ""
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='included_path'`).Scan(&previousIncludedPath); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	previousAdFingerprint := ""
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='ad_fingerprint'`).Scan(&previousAdFingerprint); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	previousSchemaVersion := ""
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='schema_version'`).Scan(&previousSchemaVersion); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM present_archives`); err != nil {
		return err
	}
	if previousRoot != "" && (previousRoot != root || previousIncludedPath != includedPath) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM archives`); err != nil {
			return err
		}
	} else if previousAdFingerprint != adFingerprint || (previousSchemaVersion != "" && previousSchemaVersion != strconv.Itoa(inventorySchemaVersion)) {
		if _, err := tx.ExecContext(ctx, `UPDATE archives SET status='stale'`); err != nil {
			return err
		}
	}
	values := map[string]string{
		"schema_version":  strconv.Itoa(inventorySchemaVersion),
		"root":            root,
		"included_path":   includedPath,
		"complete":        "0",
		"excluded_titles": strings.Join(excluded, "\n"),
		"ad_fingerprint":  adFingerprint,
		"updated_at":      strconv.FormatInt(time.Now().UTC().Unix(), 10),
	}
	for key, value := range values {
		if _, err := tx.ExecContext(ctx, `INSERT INTO inventory_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *inventoryDB) notePresent(ctx context.Context, relative string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO present_archives(archive_path) VALUES(?)`, relative)
	return err
}

func (s *inventoryDB) deleteArchive(ctx context.Context, relative string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM archives WHERE archive_path=?`, relative)
	return err
}

func (s *inventoryDB) isUnchanged(ctx context.Context, relative string, size, mtimeNS int64) (bool, error) {
	var savedSize, savedMtime int64
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT byte_size,mtime_ns,status FROM archives WHERE archive_path=?`, relative).Scan(&savedSize, &savedMtime, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return savedSize == size && savedMtime == mtimeNS && status == "ok", nil
}

func (s *inventoryDB) markArchiveStale(ctx context.Context, relative string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE archives SET status='stale' WHERE archive_path=?`, relative)
	return err
}

func (s *inventoryDB) saveArchive(ctx context.Context, relative string, size, mtimeNS int64, result archiveScanResult) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM archives WHERE archive_path=?`, relative); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO archives(archive_path,byte_size,mtime_ns,status,error,scanned_at) VALUES(?,?,?,?,?,?)`,
		relative, size, mtimeNS, result.Status, result.Error, time.Now().UTC().Unix()); err != nil {
		return err
	}
	for _, occurrence := range result.ImageMatches {
		if _, err := tx.ExecContext(ctx, `INSERT INTO image_occurrences(
archive_path,entry_index,entry_name,entry_crc32,entry_size,sha256,perceptual_hash,width,height,format,first_page,last_page,confirmed_ad_sha256
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, relative, occurrence.EntryIndex, occurrence.EntryName, occurrence.EntryCRC32,
			occurrence.EntrySize, occurrence.SHA256, occurrence.PerceptualHash, occurrence.Width, occurrence.Height, occurrence.Format,
			boolToInt(occurrence.FirstPage), boolToInt(occurrence.LastPage), occurrence.ConfirmedAdSHA256); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *inventoryDB) removeMissingArchives(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM archives WHERE archive_path NOT IN (SELECT archive_path FROM present_archives)`)
	return err
}

func (s *inventoryDB) finishRun(ctx context.Context, complete bool) error {
	value := "0"
	if complete {
		value = "1"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO inventory_meta(key,value) VALUES('complete',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO inventory_meta(key,value) VALUES('updated_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, strconv.FormatInt(time.Now().UTC().Unix(), 10))
	return err
}

func scanArchive(path string, bySize map[int64]map[string]model.AdImageSignature) archiveScanResult {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return archiveScanResult{Status: "error", Error: err.Error()}
	}
	result := archiveScanResult{Status: "ok", ImageMatches: make([]archiveOccurrence, 0)}
	firstImageIndex, lastImageIndex := -1, -1
	for index, entry := range archive.File {
		if domain.IsImageArchiveEntry(entry) {
			if firstImageIndex < 0 {
				firstImageIndex = index
			}
			lastImageIndex = index
		}
	}
	for index, entry := range archive.File {
		isFirstPage := index == firstImageIndex
		isLastPage := index == lastImageIndex
		isReviewPage := isFirstPage || isLastPage
		knownAtSize := bySize[int64(entry.UncompressedSize64)]
		if !isReviewPage && len(knownAtSize) == 0 {
			continue
		}
		if entry.UncompressedSize64 > maxInventoryImageBytes {
			if isReviewPage {
				pageLabel := "last page"
				if isFirstPage && isLastPage {
					pageLabel = "only page"
				} else if isFirstPage {
					pageLabel = "first page"
				}
				result.Error = appendInventoryError(result.Error, fmt.Sprintf("%s %q exceeds %d MiB signature limit", pageLabel, entry.Name, maxInventoryImageBytes>>20))
				result.Status = "error"
			}
			continue
		}
		data, readErr := readArchiveEntry(entry)
		if readErr != nil {
			result.Error = appendInventoryError(result.Error, fmt.Sprintf("entry %q: %v", entry.Name, readErr))
			result.Status = "error"
			continue
		}
		sum := sha256.Sum256(data)
		sha := hex.EncodeToString(sum[:])
		ad, exactMatch := knownAtSize[sha]
		occurrence := archiveOccurrence{
			EntryIndex: index, EntryName: entry.Name, EntryCRC32: entry.CRC32,
			EntrySize: int64(entry.UncompressedSize64), SHA256: sha, FirstPage: isFirstPage, LastPage: isLastPage,
		}
		if exactMatch {
			occurrence.ConfirmedAdSHA256 = ad.SHA256
		}
		if isReviewPage {
			signature, signatureErr := domain.ComputeImageSignature(data)
			if signatureErr != nil {
				pageLabel := "last page"
				if isFirstPage && isLastPage {
					pageLabel = "only page"
				} else if isFirstPage {
					pageLabel = "first page"
				}
				result.Error = appendInventoryError(result.Error, fmt.Sprintf("%s %q signature: %v", pageLabel, entry.Name, signatureErr))
				result.Status = "error"
			} else {
				occurrence.PerceptualHash = signature.PerceptualHash
				occurrence.Width = signature.Width
				occurrence.Height = signature.Height
				occurrence.Format = signature.Format
			}
		}
		if exactMatch || isReviewPage {
			result.ImageMatches = append(result.ImageMatches, occurrence)
		}
	}
	if err := archive.Close(); err != nil {
		result.Status = "error"
		result.Error = appendInventoryError(result.Error, err.Error())
	}
	return result
}

func readArchiveEntry(entry *zip.File) ([]byte, error) {
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(reader, maxInventoryImageBytes+1))
	closeErr := reader.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(data) > maxInventoryImageBytes {
		return nil, errors.New("archive entry exceeds image signature limit")
	}
	if uint64(len(data)) != entry.UncompressedSize64 {
		return nil, fmt.Errorf("uncompressed size changed: read %d bytes, header says %d", len(data), entry.UncompressedSize64)
	}
	return data, nil
}

func buildInventoryPlan(ctx context.Context, db *sql.DB, root string, excluded []string, includedPath string, ads []model.AdImageSignature) (inventoryPlan, error) {
	plan := inventoryPlan{
		Version: inventoryPlanVersion, Root: root, IncludedPath: includedPath, GeneratedAt: time.Now().UTC(),
		ExcludedTitles: excluded, ExactConfirmedMatches: []inventoryOccurrence{},
		NearConfirmedCandidates: []inventoryOccurrence{}, RepeatedFirstPages: []repeatedFirstPageGroup{},
		ArchiveErrors: []inventoryArchiveError{},
	}
	var savedSchemaVersion string
	if err := db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='schema_version'`).Scan(&savedSchemaVersion); err != nil {
		return plan, fmt.Errorf("inventory schema metadata is unavailable: %w", err)
	}
	if savedSchemaVersion != strconv.Itoa(inventorySchemaVersion) {
		return plan, errors.New("inventory schema changed; rerun the inventory scan before generating a report")
	}
	var complete, savedRoot, savedExcluded string
	if err := db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='complete'`).Scan(&complete); err != nil {
		return plan, fmt.Errorf("inventory has not been scanned: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='root'`).Scan(&savedRoot); err != nil {
		return plan, fmt.Errorf("inventory root metadata is unavailable: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='excluded_titles'`).Scan(&savedExcluded); err != nil {
		return plan, fmt.Errorf("inventory exclusion metadata is unavailable: %w", err)
	}
	savedIncludedPath := ""
	if err := db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='included_path'`).Scan(&savedIncludedPath); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return plan, fmt.Errorf("inventory include-path metadata is unavailable: %w", err)
	}
	if savedRoot != root || savedExcluded != strings.Join(excluded, "\n") || savedIncludedPath != includedPath {
		return plan, errors.New("inventory root, included path, or excluded titles changed; rerun the inventory scan before generating a report")
	}
	var savedAdFingerprint string
	if err := db.QueryRowContext(ctx, `SELECT value FROM inventory_meta WHERE key='ad_fingerprint'`).Scan(&savedAdFingerprint); err != nil {
		return plan, fmt.Errorf("inventory confirmed-ad metadata is unavailable: %w", err)
	}
	plan.ConfirmedAdCatalogSHA256 = confirmedAdFingerprint(ads)
	if savedAdFingerprint != plan.ConfirmedAdCatalogSHA256 {
		return plan, errors.New("confirmed ad signatures changed since this inventory was scanned; rerun the inventory scan before generating a report")
	}
	plan.Complete = complete == "1"
	var archivesTotal, archivesError int
	if err := db.QueryRowContext(ctx, `SELECT coalesce(sum(CASE WHEN status='ok' THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN status='error' THEN 1 ELSE 0 END),0) FROM archives`).Scan(&archivesTotal, &archivesError); err != nil {
		return plan, err
	}
	plan.Summary.ArchivesIndexed = archivesTotal
	plan.Summary.ArchivesWithErrors = archivesError

	rows, err := db.QueryContext(ctx, `SELECT a.archive_path,a.byte_size,a.mtime_ns,i.entry_index,i.entry_name,i.entry_crc32,i.entry_size,i.sha256,i.perceptual_hash,i.width,i.height,i.format,i.confirmed_ad_sha256,i.first_page,i.last_page
FROM image_occurrences i JOIN archives a ON a.archive_path=i.archive_path WHERE a.status='ok' ORDER BY a.archive_path,i.entry_index`)
	if err != nil {
		return plan, err
	}
	defer rows.Close()
	firstPagesBySHA := make(map[string][]inventoryOccurrence)
	firstPagesByPerceptualHash := make(map[string][]inventoryOccurrence)
	reviewPagesByPerceptualHash := make(map[string][]inventoryOccurrence)
	for rows.Next() {
		var occurrence inventoryOccurrence
		var adSHA string
		var firstPage, lastPage int
		if err := rows.Scan(&occurrence.ArchivePath, &occurrence.ArchiveSize, &occurrence.ArchiveModTimeNS,
			&occurrence.EntryIndex, &occurrence.EntryName, &occurrence.EntryCRC32, &occurrence.EntrySize,
			&occurrence.SHA256, &occurrence.PerceptualHash, &occurrence.Width, &occurrence.Height, &occurrence.Format, &adSHA, &firstPage, &lastPage); err != nil {
			return plan, err
		}
		if titleExcluded(occurrence.ArchivePath, excluded) || !pathInInventoryScope(occurrence.ArchivePath, includedPath) {
			continue
		}
		occurrence.FirstPage = firstPage != 0
		occurrence.LastPage = lastPage != 0
		if adSHA != "" {
			occurrence.ConfirmedAdSHA256 = adSHA
			plan.ExactConfirmedMatches = append(plan.ExactConfirmedMatches, occurrence)
		}
		if occurrence.FirstPage {
			firstPagesBySHA[occurrence.SHA256] = append(firstPagesBySHA[occurrence.SHA256], occurrence)
			if occurrence.PerceptualHash != "" {
				firstPagesByPerceptualHash[occurrence.PerceptualHash] = append(firstPagesByPerceptualHash[occurrence.PerceptualHash], occurrence)
			}
		}
		if (occurrence.FirstPage || occurrence.LastPage) && occurrence.PerceptualHash != "" {
			reviewPagesByPerceptualHash[occurrence.PerceptualHash] = append(reviewPagesByPerceptualHash[occurrence.PerceptualHash], occurrence)
		}
	}
	if err := rows.Err(); err != nil {
		return plan, err
	}

	adsBySHA := make(map[string]model.AdImageSignature, len(ads))
	for _, ad := range ads {
		adsBySHA[ad.SHA256] = ad
	}
	for index := range plan.ExactConfirmedMatches {
		if ad, found := adsBySHA[plan.ExactConfirmedMatches[index].ConfirmedAdSHA256]; found {
			plan.ExactConfirmedMatches[index].ConfirmedAdCopy = ad.CopyPath
			plan.ExactConfirmedMatches[index].ConfirmedAdSummary = ad.Description
		}
	}
	for _, ad := range ads {
		adHash, err := strconv.ParseUint(ad.PerceptualHash, 16, 64)
		if err != nil {
			continue
		}
		for _, occurrences := range reviewPagesByPerceptualHash {
			for _, occurrence := range occurrences {
				if occurrence.SHA256 == ad.SHA256 {
					continue
				}
				candidateHash, err := strconv.ParseUint(occurrence.PerceptualHash, 16, 64)
				if err != nil {
					continue
				}
				distance := bits.OnesCount64(candidateHash ^ adHash)
				if distance > nearAdHashDistance {
					continue
				}
				candidate := occurrence
				candidate.ConfirmedAdSHA256 = ad.SHA256
				candidate.ConfirmedAdCopy = ad.CopyPath
				candidate.ConfirmedAdSummary = ad.Description
				candidate.PerceptualDistance = distance
				plan.NearConfirmedCandidates = append(plan.NearConfirmedCandidates, candidate)
			}
		}
	}

	for sha, occurrences := range firstPagesBySHA {
		if len(occurrences) < 2 {
			continue
		}
		plan.RepeatedFirstPages = append(plan.RepeatedFirstPages, repeatedFirstPageGroup{
			MatchType: "sha256", SHA256: sha, Count: len(occurrences), Occurrences: occurrences,
		})
	}
	for perceptualHash, occurrences := range firstPagesByPerceptualHash {
		if len(occurrences) < 2 {
			continue
		}
		uniqueSHA := make(map[string]struct{}, len(occurrences))
		for _, occurrence := range occurrences {
			uniqueSHA[occurrence.SHA256] = struct{}{}
		}
		if len(uniqueSHA) < 2 {
			continue
		}
		plan.RepeatedFirstPages = append(plan.RepeatedFirstPages, repeatedFirstPageGroup{
			MatchType: "perceptual-hash", PerceptualHash: perceptualHash,
			Count: len(occurrences), Occurrences: occurrences,
		})
	}
	var errorRows *sql.Rows
	errorRows, err = db.QueryContext(ctx, `SELECT archive_path,error FROM archives WHERE status='error' ORDER BY archive_path`)
	if err != nil {
		return plan, err
	}
	defer errorRows.Close()
	for errorRows.Next() {
		var archiveError inventoryArchiveError
		if err := errorRows.Scan(&archiveError.ArchivePath, &archiveError.Error); err != nil {
			return plan, err
		}
		if !titleExcluded(archiveError.ArchivePath, excluded) {
			plan.ArchiveErrors = append(plan.ArchiveErrors, archiveError)
		}
	}
	if err := errorRows.Err(); err != nil {
		return plan, err
	}
	sort.Slice(plan.NearConfirmedCandidates, func(i, j int) bool {
		if plan.NearConfirmedCandidates[i].PerceptualDistance != plan.NearConfirmedCandidates[j].PerceptualDistance {
			return plan.NearConfirmedCandidates[i].PerceptualDistance < plan.NearConfirmedCandidates[j].PerceptualDistance
		}
		if occurrenceLess(plan.NearConfirmedCandidates[i], plan.NearConfirmedCandidates[j]) {
			return true
		}
		if occurrenceLess(plan.NearConfirmedCandidates[j], plan.NearConfirmedCandidates[i]) {
			return false
		}
		return plan.NearConfirmedCandidates[i].ConfirmedAdSHA256 < plan.NearConfirmedCandidates[j].ConfirmedAdSHA256
	})
	sort.Slice(plan.RepeatedFirstPages, func(i, j int) bool {
		if plan.RepeatedFirstPages[i].Count != plan.RepeatedFirstPages[j].Count {
			return plan.RepeatedFirstPages[i].Count > plan.RepeatedFirstPages[j].Count
		}
		if plan.RepeatedFirstPages[i].MatchType != plan.RepeatedFirstPages[j].MatchType {
			return plan.RepeatedFirstPages[i].MatchType < plan.RepeatedFirstPages[j].MatchType
		}
		if plan.RepeatedFirstPages[i].SHA256 != plan.RepeatedFirstPages[j].SHA256 {
			return plan.RepeatedFirstPages[i].SHA256 < plan.RepeatedFirstPages[j].SHA256
		}
		return plan.RepeatedFirstPages[i].PerceptualHash < plan.RepeatedFirstPages[j].PerceptualHash
	})
	plan.Summary.ExactConfirmedMatches = len(plan.ExactConfirmedMatches)
	plan.Summary.NearConfirmedCandidates = len(plan.NearConfirmedCandidates)
	plan.Summary.RepeatedFirstPageGroups = len(plan.RepeatedFirstPages)
	return plan, nil
}

func confirmedAdFingerprint(ads []model.AdImageSignature) string {
	type fingerprintRow struct {
		SHA256         string `json:"sha256"`
		ByteSize       int64  `json:"byteSize"`
		PerceptualAlgo string `json:"perceptualAlgorithm"`
		PerceptualHash string `json:"perceptualHash"`
		CopyPath       string `json:"copyPath"`
	}
	rows := make([]fingerprintRow, 0, len(ads))
	for _, ad := range ads {
		rows = append(rows, fingerprintRow{
			SHA256: ad.SHA256, ByteSize: ad.ByteSize, PerceptualAlgo: ad.PerceptualAlgo,
			PerceptualHash: ad.PerceptualHash, CopyPath: ad.CopyPath,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].SHA256 < rows[j].SHA256 })
	encoded, _ := json.Marshal(rows)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func writeInventoryPlan(ctx context.Context, opts inventoryOptions) (inventoryPlan, error) {
	if err := validateInventoryOptions(opts, true); err != nil {
		return inventoryPlan{}, err
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return inventoryPlan{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return inventoryPlan{}, fmt.Errorf("resolve manga root symlinks: %w", err)
	}
	ads, err := loadConfirmedAds(ctx, opts.DatabasePath, root)
	if err != nil {
		return inventoryPlan{}, err
	}
	store, err := openInventoryDB(opts.InventoryPath)
	if err != nil {
		return inventoryPlan{}, err
	}
	defer store.db.Close()
	includePath, err := normalizeInventoryIncludePath(opts.IncludePath)
	if err != nil {
		return inventoryPlan{}, err
	}
	plan, err := buildInventoryPlan(ctx, store.db, root, parseExcludedTitles(opts.ExcludeTitle), includePath, ads)
	if err != nil {
		return plan, err
	}
	if err := writePlan(opts.PlanPath, plan); err != nil {
		return plan, err
	}
	return plan, nil
}

func writePlan(path string, plan inventoryPlan) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create inventory plan directory: %w", err)
	}
	contents, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return fmt.Errorf("encode inventory plan: %w", err)
	}
	contents = append(contents, '\n')
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create inventory plan temporary file: %w", err)
	}
	if _, err := file.Write(contents); err != nil {
		_ = file.Close()
		return fmt.Errorf("write inventory plan: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync inventory plan: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close inventory plan: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("publish inventory plan: %w", err)
	}
	return nil
}

func parseExcludedTitles(value string) []string {
	parts := strings.Split(value, ",")
	unique := make(map[string]string)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		unique[strings.ToLower(part)] = part
	}
	result := make([]string, 0, len(unique))
	for _, title := range unique {
		result = append(result, title)
	}
	sort.Slice(result, func(i, j int) bool { return strings.ToLower(result[i]) < strings.ToLower(result[j]) })
	return result
}

func titleExcluded(relative string, excluded []string) bool {
	components := strings.Split(filepath.ToSlash(relative), "/")
	if len(components) < 2 {
		return false
	}
	for _, component := range components[:len(components)-1] {
		for _, title := range excluded {
			if strings.EqualFold(component, title) {
				return true
			}
		}
	}
	return false
}

func isImageArchivePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cbz", ".zip":
		return true
	default:
		return false
	}
}

func appendInventoryError(current, next string) string {
	if current == "" {
		return next
	}
	if len(current) > 1200 {
		return current
	}
	return current + "; " + next
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func occurrenceLess(left, right inventoryOccurrence) bool {
	if left.ArchivePath != right.ArchivePath {
		return left.ArchivePath < right.ArchivePath
	}
	return left.EntryIndex < right.EntryIndex
}

func printInventorySummary(summary inventorySummary) {
	fmt.Printf("archives processed=%d unchanged=%d errors=%d; exact confirmed ad entries=%d; perceptual review candidates=%d; repeated first-page groups=%d\n",
		summary.ArchivesProcessed, summary.ArchivesSkipped, summary.ArchivesWithErrors,
		summary.ExactConfirmedMatches, summary.NearConfirmedCandidates, summary.RepeatedFirstPageGroups)
}
