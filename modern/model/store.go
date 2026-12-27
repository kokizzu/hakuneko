package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	DefaultMaxConcurrentDownloads = 16
	MinMaxConcurrentDownloads     = 1
	MaxMaxConcurrentDownloads     = 16
)

type Store struct {
	db   *sql.DB
	path string
}

var (
	ErrExistingChapterPathConflict = errors.New("downloaded chapter already points to a different archive")
	ErrChapterDownloadActive       = errors.New("chapter is currently downloading")
)

type DatabaseUsage struct {
	DatabaseBytes int64                `json:"databaseBytes"`
	WALBytes      int64                `json:"walBytes"`
	TotalBytes    int64                `json:"totalBytes"`
	PageSize      int64                `json:"pageSize"`
	PageCount     int64                `json:"pageCount"`
	FreePages     int64                `json:"freePages"`
	Tables        []DatabaseTableUsage `json:"tables"`
}

type DatabaseTableUsage struct {
	Name      string `json:"name"`
	Rows      int64  `json:"rows"`
	SizeBytes int64  `json:"sizeBytes"`
}

type Summary struct {
	Bookmarks          int              `json:"bookmarks"`
	Connectors         int              `json:"connectors"`
	DownloadedChapters int              `json:"downloadedChapters"`
	ByConnector        []ConnectorCount `json:"byConnector"`
	ImportedAt         time.Time        `json:"importedAt,omitempty"`
}

type ConnectorCount struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type ScanStatus struct {
	State            string    `json:"state"`
	Checked          int       `json:"checked"`
	Total            int       `json:"total"`
	Supported        int       `json:"supported"`
	Queued           int       `json:"queued"`
	Errors           int       `json:"errors"`
	Unsupported      int       `json:"unsupported"`
	Deferred         int       `json:"deferred"`
	RateLimitSkipped int       `json:"rateLimitSkipped"`
	OneshotSkipped   int       `json:"oneshotSkipped"`
	StartedAt        time.Time `json:"startedAt,omitempty"`
	UpdatedAt        time.Time `json:"updatedAt,omitempty"`
	LastError        string    `json:"lastError,omitempty"`
}

type BookmarkScanAttempt struct {
	Connector string
	MangaID   string
	CheckedAt time.Time
}

type ConnectorOutcome struct {
	Connector string    `json:"connector"`
	Outcome   string    `json:"outcome"`
	Category  string    `json:"category"`
	Count     int       `json:"count"`
	LastAt    time.Time `json:"lastAt"`
}

type DownloadedChapter struct {
	Connector string `json:"connector"`
	MangaID   string `json:"mangaId"`
	TitleKey  string `json:"titleKey"`
	Title     string `json:"title"`
	PageCount int    `json:"pageCount"`
	Path      string `json:"-"`
}

type ChapterQueueItem struct {
	Connector  string    `json:"connector"`
	MangaID    string    `json:"mangaId"`
	MangaTitle string    `json:"mangaTitle"`
	ChapterID  string    `json:"chapterId"`
	Title      string    `json:"title"`
	Language   string    `json:"language"`
	State      string    `json:"state"`
	Error      string    `json:"error,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type ChapterQueueCounts struct {
	Pending     int `json:"pending"`
	Downloading int `json:"downloading"`
	Failed      int `json:"failed"`
}

type ChapterQueueConnectorSummary struct {
	Connector      string `json:"connector"`
	QueuedChapters int    `json:"queuedChapters"`
	QueuedTitles   int    `json:"queuedTitles"`
	Downloading    int    `json:"downloading"`
}

type ChapterQueueFailureGroup struct {
	Connector string `json:"connector"`
	Error     string `json:"error"`
	Count     int    `json:"count"`
}

type ChapterQueueState struct {
	State    string `json:"state"`
	Error    string `json:"error,omitempty"`
	Title    string `json:"title,omitempty"`
	Language string `json:"language,omitempty"`
}

type DownloadedChapterFile struct {
	Connector     string
	MangaID       string
	TitleKey      string
	Title         string
	Path          string
	PageCount     int
	FileSizeBytes int64
}

type CachedBookmarkChapter struct {
	Connector string
	MangaID   string
	Chapter   CachedChapter
}

type DownloadedUsage struct {
	Bytes               int64 `json:"bytes"`
	Chapters            int   `json:"chapters"`
	Pages               int   `json:"pages"`
	PageCountedChapters int   `json:"pageCountedChapters"`
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	db, err := sql.Open("sqlite", sqliteDataSourceName(path))
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db, path: path}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure database: %w", err)
	}
	if err := store.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.migrateSourceCatalog(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.migrateCanonicalTitleStorage(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// OpenExisting opens a database without running migrations. It is intended for
// administrative operations that must not change the live schema implicitly.
func OpenExisting(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("database path is required")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("database file is unavailable: %w", err)
	}
	db, err := sql.Open("sqlite", sqliteDataSourceName(path))
	if err != nil {
		return nil, fmt.Errorf("open existing database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure existing database: %w", err)
	}
	return &Store{db: db, path: path}, nil
}

func sqliteDataSourceName(path string) string {
	if path == ":memory:" {
		path = "file::memory:"
	}
	var dsn *url.URL
	if strings.HasPrefix(path, "file:") {
		parsed, err := url.Parse(path)
		if err == nil {
			dsn = parsed
		}
	}
	if dsn == nil {
		dsn = &url.URL{Scheme: "file", Path: path}
	}
	query := dsn.Query()
	query.Set("_txlock", "immediate")
	dsn.RawQuery = query.Encode()
	return dsn.String()
}

func (s *Store) Close() error { return s.db.Close() }

// DataVersion returns SQLite's connection-local version counter. It advances
// when another database connection commits, which lets long-lived readers
// detect changes made by one-shot maintenance tools.
func (s *Store) DataVersion(ctx context.Context) (int64, error) {
	var version int64
	err := s.db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version)
	return version, err
}

func (s *Store) DatabaseUsage(ctx context.Context) (DatabaseUsage, error) {
	usage := DatabaseUsage{Tables: make([]DatabaseTableUsage, 0)}
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&usage.PageCount); err != nil {
		return DatabaseUsage{}, fmt.Errorf("read SQLite page count: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&usage.PageSize); err != nil {
		return DatabaseUsage{}, fmt.Errorf("read SQLite page size: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&usage.FreePages); err != nil {
		return DatabaseUsage{}, fmt.Errorf("read SQLite freelist count: %w", err)
	}
	if s.path == ":memory:" {
		usage.DatabaseBytes = usage.PageCount * usage.PageSize
	} else {
		info, err := os.Stat(s.path)
		if err != nil {
			return DatabaseUsage{}, fmt.Errorf("stat SQLite database %q: %w", s.path, err)
		}
		usage.DatabaseBytes = info.Size()
		if walInfo, err := os.Stat(s.path + "-wal"); err == nil {
			usage.WALBytes = walInfo.Size()
		} else if !errors.Is(err, os.ErrNotExist) {
			return DatabaseUsage{}, fmt.Errorf("stat SQLite WAL %q: %w", s.path+"-wal", err)
		}
	}
	usage.TotalBytes = usage.DatabaseBytes + usage.WALBytes

	tableRows, err := s.db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return DatabaseUsage{}, fmt.Errorf("list SQLite tables: %w", err)
	}
	for tableRows.Next() {
		var name string
		if err := tableRows.Scan(&name); err != nil {
			_ = tableRows.Close()
			return DatabaseUsage{}, fmt.Errorf("read SQLite table name: %w", err)
		}
		usage.Tables = append(usage.Tables, DatabaseTableUsage{Name: name})
	}
	if err := tableRows.Err(); err != nil {
		_ = tableRows.Close()
		return DatabaseUsage{}, fmt.Errorf("iterate SQLite tables: %w", err)
	}
	if err := tableRows.Close(); err != nil {
		return DatabaseUsage{}, fmt.Errorf("close SQLite table list: %w", err)
	}

	for index := range usage.Tables {
		name := usage.Tables[index].Name
		query := `SELECT count(*) FROM "` + strings.ReplaceAll(name, `"`, `""`) + `"`
		if err := s.db.QueryRowContext(ctx, query).Scan(&usage.Tables[index].Rows); err != nil {
			return DatabaseUsage{}, fmt.Errorf("count rows in SQLite table %q: %w", name, err)
		}
	}
	pageRows, err := s.db.QueryContext(ctx, `SELECT m.tbl_name,sum(d.pgsize)
FROM dbstat d JOIN sqlite_master m ON m.name=d.name
WHERE m.type IN ('table','index') AND m.tbl_name NOT LIKE 'sqlite_%'
GROUP BY m.tbl_name`)
	if err != nil {
		return DatabaseUsage{}, fmt.Errorf("measure SQLite table pages: %w", err)
	}
	defer pageRows.Close()
	sizeByTable := make(map[string]int64, len(usage.Tables))
	for pageRows.Next() {
		var name string
		var size int64
		if err := pageRows.Scan(&name, &size); err != nil {
			return DatabaseUsage{}, fmt.Errorf("read SQLite table page usage: %w", err)
		}
		sizeByTable[name] = size
	}
	if err := pageRows.Err(); err != nil {
		return DatabaseUsage{}, fmt.Errorf("iterate SQLite table page usage: %w", err)
	}
	for index := range usage.Tables {
		usage.Tables[index].SizeBytes = sizeByTable[usage.Tables[index].Name]
	}
	return usage, nil
}

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS bookmarks (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  connector_name TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  tags_json TEXT NOT NULL DEFAULT '[]',
  imported_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id)
);
CREATE INDEX IF NOT EXISTS idx_bookmarks_title ON bookmarks(title COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_bookmarks_connector ON bookmarks(connector);
CREATE TABLE IF NOT EXISTS manga_ratings (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  rating REAL,
  rating_count INTEGER,
  matched_title TEXT NOT NULL DEFAULT '',
  mal_id TEXT NOT NULL DEFAULT '',
  source_url TEXT NOT NULL DEFAULT '',
  match_status TEXT NOT NULL DEFAULT '',
  catalog_sha256 TEXT NOT NULL DEFAULT '',
  ranking_sha256 TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_manga_ratings_rating ON manga_ratings(rating);
CREATE TABLE IF NOT EXISTS ad_image_signatures (
  sha256 TEXT PRIMARY KEY,
  byte_size INTEGER NOT NULL CHECK(byte_size >= 0),
  perceptual_algorithm TEXT NOT NULL DEFAULT 'phash64-v1',
  perceptual_hash TEXT NOT NULL,
  width INTEGER NOT NULL CHECK(width > 0),
  height INTEGER NOT NULL CHECK(height > 0),
  format TEXT NOT NULL DEFAULT '',
  classification TEXT NOT NULL CHECK(classification IN ('candidate','confirmed-ad','not-ad')),
  description TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '',
  copy_path TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ad_image_signatures_match ON ad_image_signatures(classification,perceptual_hash);
CREATE TABLE IF NOT EXISTS manga_rating_dataset_cache (
  dataset TEXT PRIMARY KEY,
  etag TEXT NOT NULL DEFAULT '',
  last_modified TEXT NOT NULL DEFAULT '',
  sha256 TEXT NOT NULL,
  compressed_csv BLOB NOT NULL,
  fetched_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS manga_rating_refresh_state (
  singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
  state TEXT NOT NULL DEFAULT 'idle',
  started_at INTEGER,
  updated_at INTEGER,
  total INTEGER NOT NULL DEFAULT 0,
  matched INTEGER NOT NULL DEFAULT 0,
  unmatched INTEGER NOT NULL DEFAULT 0,
  failed INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT ''
);
INSERT OR IGNORE INTO manga_rating_refresh_state(singleton) VALUES (1);
CREATE TABLE IF NOT EXISTS deleted_titles (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  title TEXT NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  deleted_at INTEGER NOT NULL,
  was_read INTEGER NOT NULL DEFAULT 0,
  last_read_chapter TEXT NOT NULL DEFAULT '',
  last_read_status TEXT NOT NULL DEFAULT '',
  last_read_page INTEGER NOT NULL DEFAULT 0,
  last_read_at INTEGER,
  downloaded_chapters INTEGER NOT NULL DEFAULT 0,
  preserved_files_json TEXT NOT NULL DEFAULT '[]',
  restored_at INTEGER,
  restore_reason TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (connector, manga_id)
);
CREATE TABLE IF NOT EXISTS scan_status (
  singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
  state TEXT NOT NULL DEFAULT 'idle',
  checked INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
	 supported INTEGER NOT NULL DEFAULT 0,
  queued INTEGER NOT NULL DEFAULT 0,
  errors INTEGER NOT NULL DEFAULT 0,
  unsupported INTEGER NOT NULL DEFAULT 0,
  deferred INTEGER NOT NULL DEFAULT 0,
  rate_limit_skipped INTEGER NOT NULL DEFAULT 0,
  oneshot_skipped INTEGER NOT NULL DEFAULT 0,
  started_at INTEGER,
  updated_at INTEGER,
  last_error TEXT NOT NULL DEFAULT ''
);
INSERT OR IGNORE INTO scan_status(singleton) VALUES (1);
CREATE TABLE IF NOT EXISTS chapters (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  chapter_id TEXT NOT NULL,
  title TEXT NOT NULL,
  language TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'available',
  download_path TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id, chapter_id, language),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS bookmark_scan_baselines (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  initialized_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS downloaded_chapters (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  title_key TEXT NOT NULL,
  title TEXT NOT NULL,
  download_path TEXT NOT NULL,
  page_count INTEGER NOT NULL DEFAULT 0,
  discovered_at INTEGER NOT NULL,
  downloaded_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (connector, manga_id, title_key),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS reading_progress (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  chapter_id TEXT NOT NULL DEFAULT '',
  title_key TEXT NOT NULL DEFAULT '',
  chapter_title TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'started',
  page_number INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS chapter_read_states (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  title_key TEXT NOT NULL,
  chapter_id TEXT NOT NULL DEFAULT '',
  chapter_title TEXT NOT NULL,
  read_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id, title_key)
);
CREATE INDEX IF NOT EXISTS idx_chapter_read_states_title ON chapter_read_states(connector,manga_id,read_at);
CREATE TABLE IF NOT EXISTS imports (
  source TEXT PRIMARY KEY,
  content_hash BLOB NOT NULL,
  imported_at INTEGER NOT NULL,
  bookmark_count INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS connector_outcomes (
  connector TEXT NOT NULL,
  outcome TEXT NOT NULL,
  category TEXT NOT NULL,
  count INTEGER NOT NULL DEFAULT 0,
  last_at INTEGER NOT NULL,
  PRIMARY KEY (connector, outcome, category)
);
CREATE TABLE IF NOT EXISTS app_settings (
  key TEXT PRIMARY KEY,
  value INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS connector_cooldowns (
  connector TEXT PRIMARY KEY,
  skip_until INTEGER NOT NULL,
  last_error TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS chapter_cache (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  chapter_id TEXT NOT NULL,
  title TEXT NOT NULL,
  chapter_number TEXT NOT NULL DEFAULT '',
  language TEXT NOT NULL DEFAULT '',
  checked_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id, chapter_id, language),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS bookmark_scan_attempts (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  checked_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_bookmark_scan_attempts_checked ON bookmark_scan_attempts(checked_at);
CREATE INDEX IF NOT EXISTS idx_chapters_state_connector_updated ON chapters(state,connector,updated_at);
CREATE INDEX IF NOT EXISTS idx_chapters_bookmark_state ON chapters(connector,manga_id,state);`)
	if err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	for _, column := range []struct{ name, definition string }{
		{"catalog_sha256", "TEXT NOT NULL DEFAULT ''"},
		{"ranking_sha256", "TEXT NOT NULL DEFAULT ''"},
	} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE manga_ratings ADD COLUMN `+column.name+` `+column.definition); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("add manga rating %s: %w", column.name, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE deleted_titles ADD COLUMN reason TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add deleted-title reason: %w", err)
	}
	for _, column := range []struct{ name, definition string }{
		{"last_read_status", "TEXT NOT NULL DEFAULT ''"},
		{"last_read_page", "INTEGER NOT NULL DEFAULT 0"},
		{"preserved_files_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"restored_at", "INTEGER"},
		{"restore_reason", "TEXT NOT NULL DEFAULT ''"},
	} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE deleted_titles ADD COLUMN `+column.name+` `+column.definition); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("add deleted-title %s: %w", column.name, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `DROP TRIGGER IF EXISTS prevent_deleted_title_bookmark_insert;
CREATE TRIGGER prevent_deleted_title_bookmark_insert
BEFORE INSERT ON bookmarks
WHEN EXISTS (SELECT 1 FROM deleted_titles WHERE connector=NEW.connector AND manga_id=NEW.manga_id AND restored_at IS NULL)
BEGIN
  SELECT RAISE(ABORT, 'title was previously deleted by user');
END;`); err != nil {
		return fmt.Errorf("migrate deleted-title restore guard: %w", err)
	}
	for _, column := range []string{"supported", "unsupported", "deferred", "rate_limit_skipped", "oneshot_skipped"} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE scan_status ADD COLUMN `+column+` INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("add scan %s counter: %w", column, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE bookmarks ADD COLUMN tags_json TEXT NOT NULL DEFAULT '[]'`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add bookmark tags: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE chapter_cache ADD COLUMN chapter_number TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add cached chapter number: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE downloaded_chapters ADD COLUMN page_count INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add downloaded chapter page count: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE downloaded_chapters ADD COLUMN downloaded_at INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add downloaded chapter timestamp: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE downloaded_chapters ADD COLUMN file_size_bytes INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add downloaded chapter archive size: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_downloaded_chapters_latest ON downloaded_chapters(connector,manga_id,downloaded_at)`); err != nil {
		return fmt.Errorf("index downloaded chapter timestamps: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE downloaded_chapters SET downloaded_at=discovered_at WHERE downloaded_at=0`); err != nil {
		return fmt.Errorf("backfill downloaded chapter timestamps: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE reading_progress ADD COLUMN status TEXT NOT NULL DEFAULT 'started'`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add reading progress status: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE reading_progress ADD COLUMN page_number INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add reading progress page number: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO bookmark_scan_attempts(connector,manga_id,checked_at)
SELECT connector,manga_id,MAX(checked_at) FROM chapter_cache GROUP BY connector,manga_id`); err != nil {
		return fmt.Errorf("backfill bookmark scan attempts: %w", err)
	}
	return nil
}

func (s *Store) ImportLegacy(ctx context.Context, source string, data []byte) (int, bool, error) {
	bookmarks, err := decodeLegacyBookmarks(data)
	if err != nil {
		return 0, false, fmt.Errorf("decode legacy bookmarks: %w", err)
	}
	if len(bookmarks) == 0 {
		return 0, false, errors.New("legacy bookmark file contained no valid bookmarks")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	contentHash := hashBytes(data)
	var previous []byte
	_ = tx.QueryRowContext(ctx, `SELECT content_hash FROM imports WHERE source = ?`, source).Scan(&previous)
	changed := string(previous) != string(contentHash)
	if !changed {
		return len(bookmarks), false, tx.Commit()
	}
	now := time.Now().UTC().Unix()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO bookmarks(connector,manga_id,connector_name,title,imported_at)
SELECT ?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM deleted_titles WHERE connector=? AND manga_id=?)
ON CONFLICT(connector,manga_id) DO UPDATE SET connector_name=excluded.connector_name,title=excluded.title`)
	if err != nil {
		return 0, false, err
	}
	defer stmt.Close()
	for _, bookmark := range bookmarks {
		if _, err := stmt.ExecContext(ctx, bookmark.Connector, bookmark.MangaID, bookmark.ConnectorName, bookmark.Title, now, bookmark.Connector, bookmark.MangaID); err != nil {
			return 0, false, fmt.Errorf("import %s/%s: %w", bookmark.Connector, bookmark.MangaID, err)
		}
		if _, _, err := syncCanonicalTitleSourceTx(ctx, tx, bookmark.Connector, bookmark.MangaID); err != nil {
			return 0, false, fmt.Errorf("index imported canonical title %s: %w", bookmark.Title, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO imports(source,content_hash,imported_at,bookmark_count) VALUES(?,?,?,?)
ON CONFLICT(source) DO UPDATE SET content_hash=excluded.content_hash,imported_at=excluded.imported_at,bookmark_count=excluded.bookmark_count`, source, contentHash, now, len(bookmarks)); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return len(bookmarks), true, nil
}

func (s *Store) Summary(ctx context.Context) (Summary, error) {
	var result Summary
	if err := s.db.QueryRowContext(ctx, `SELECT count(*),count(DISTINCT connector) FROM bookmarks`).Scan(&result.Bookmarks, &result.Connectors); err != nil {
		return result, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM downloaded_chapters`).Scan(&result.DownloadedChapters); err != nil {
		return result, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT connector, max(connector_name), count(*) FROM bookmarks GROUP BY connector ORDER BY count(*) DESC, connector`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ConnectorCount
		if err := rows.Scan(&item.ID, &item.Name, &item.Count); err != nil {
			return result, err
		}
		item.Name = strings.TrimSpace(item.Name)
		result.ByConnector = append(result.ByConnector, item)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	_ = s.db.QueryRowContext(ctx, `SELECT imported_at FROM imports ORDER BY imported_at DESC LIMIT 1`).Scan((*unixTime)(&result.ImportedAt))
	return result, nil
}

func (s *Store) ImportExistingChapters(ctx context.Context, entries []ExistingChapter) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,page_count,discovered_at,downloaded_at,file_size_bytes)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id,title_key) DO UPDATE SET title=excluded.title,download_path=excluded.download_path,page_count=CASE WHEN excluded.page_count>0 THEN excluded.page_count ELSE downloaded_chapters.page_count END,downloaded_at=excluded.downloaded_at,file_size_bytes=excluded.file_size_bytes`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	now := time.Now().UTC().Unix()
	inserted := 0
	for _, item := range entries {
		result, err := stmt.ExecContext(ctx, item.Connector, item.MangaID, item.TitleKey, item.Title, item.Path, item.PageCount, now, downloadedFileTimestamp(item.Path, now), downloadedFileSize(item.Path))
		if err != nil {
			return 0, err
		}
		count, _ := result.RowsAffected()
		inserted += int(count)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return inserted, nil
}

func (s *Store) HasDownloadedChapter(ctx context.Context, connector, mangaID, titleKey string) (bool, error) {
	var path string
	err := s.db.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, connector, mangaID, titleKey).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); err == nil {
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, connector, mangaID, titleKey); err != nil {
		return false, err
	}
	return false, nil
}

type unixTime time.Time

func (u *unixTime) Scan(src any) error {
	if src == nil {
		*u = unixTime(time.Time{})
		return nil
	}
	value, ok := src.(int64)
	if !ok {
		return fmt.Errorf("unexpected timestamp type %T", src)
	}
	*u = unixTime(time.Unix(value, 0).UTC())
	return nil
}

func (s *Store) ListBookmarks(ctx context.Context, query, connector string, limit, offset int) ([]Bookmark, int, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	query = strings.TrimSpace(query)
	like := "%" + query + "%"
	search := `b.title LIKE ? COLLATE NOCASE OR b.manga_id LIKE ? COLLATE NOCASE OR b.tags_json LIKE ? COLLATE NOCASE`
	args := []any{connector, connector, query, like, like, like}
	terms := strings.Fields(query)
	if len(terms) > 1 {
		termMatches := make([]string, 0, len(terms))
		for _, term := range terms {
			termMatches = append(termMatches, `EXISTS (SELECT 1 FROM json_each(b.tags_json) AS bookmark_tag WHERE bookmark_tag.type = 'text' AND bookmark_tag.value LIKE ? COLLATE NOCASE)`)
			args = append(args, "%"+term+"%")
		}
		search += ` OR (` + strings.Join(termMatches, ` AND `) + `)`
	}
	where := `WHERE (? = '' OR b.connector = ?) AND (? = '' OR (` + search + `))`
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM bookmarks b `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.connector,b.connector_name,b.manga_id,b.title,b.tags_json,b.imported_at,
r.rating,r.rating_count,r.matched_title,r.mal_id,r.source_url,r.match_status,r.updated_at,
(SELECT MAX(d.downloaded_at) FROM downloaded_chapters d WHERE d.connector=b.connector AND d.manga_id=b.manga_id),
COALESCE(p.chapter_title,''),COALESCE(p.chapter_id,''),COALESCE(p.title_key,''),COALESCE(p.status,''),p.updated_at,COALESCE(p.page_number,0)
FROM bookmarks b LEFT JOIN manga_ratings r ON r.connector=b.connector AND r.manga_id=b.manga_id
LEFT JOIN reading_progress p ON p.connector=b.connector AND p.manga_id=b.manga_id `+where+` ORDER BY b.title COLLATE NOCASE,b.connector LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]Bookmark, 0, limit)
	for rows.Next() {
		var item Bookmark
		var tagsJSON string
		var importedAt int64
		var rating sql.NullFloat64
		var ratingCount sql.NullInt64
		var ratingMatchedTitle, ratingMALID, ratingSourceURL, ratingMatchStatus sql.NullString
		var ratingUpdatedAt sql.NullInt64
		var lastDownloadedAt sql.NullInt64
		var lastReadAt sql.NullInt64
		if err := rows.Scan(&item.Connector, &item.ConnectorName, &item.MangaID, &item.Title, &tagsJSON, &importedAt, &rating, &ratingCount, &ratingMatchedTitle, &ratingMALID, &ratingSourceURL, &ratingMatchStatus, &ratingUpdatedAt, &lastDownloadedAt, &item.LastReadChapter, &item.LastReadChapterID, &item.LastReadTitleKey, &item.LastReadStatus, &lastReadAt, &item.LastReadPage); err != nil {
			return nil, 0, err
		}
		if rating.Valid {
			item.Rating = &rating.Float64
		}
		if ratingCount.Valid {
			item.RatingCount = &ratingCount.Int64
		}
		item.RatingMatchedTitle = ratingMatchedTitle.String
		item.RatingMALID = ratingMALID.String
		item.RatingSourceURL = ratingSourceURL.String
		item.RatingMatchStatus = ratingMatchStatus.String
		if ratingUpdatedAt.Valid && ratingUpdatedAt.Int64 > 0 {
			updatedAt := time.Unix(ratingUpdatedAt.Int64, 0).UTC()
			item.RatingUpdatedAt = &updatedAt
		}
		if err := json.Unmarshal([]byte(tagsJSON), &item.Tags); err != nil {
			return nil, 0, fmt.Errorf("decode tags for bookmark %s/%s: %w", item.Connector, item.MangaID, err)
		}
		item.ImportedAt = time.Unix(importedAt, 0).UTC()
		if lastDownloadedAt.Valid && lastDownloadedAt.Int64 > 0 {
			downloadedAt := time.Unix(lastDownloadedAt.Int64, 0).UTC()
			item.LastDownloadedAt = &downloadedAt
		}
		if lastReadAt.Valid && lastReadAt.Int64 > 0 {
			readAt := time.Unix(lastReadAt.Int64, 0).UTC()
			item.LastReadAt = &readAt
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (s *Store) GetBookmark(ctx context.Context, connector, mangaID string) (Bookmark, error) {
	var bookmark Bookmark
	var tagsJSON string
	var importedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT connector,connector_name,manga_id,title,tags_json,imported_at FROM bookmarks WHERE connector=? AND manga_id=?`, connector, mangaID).
		Scan(&bookmark.Connector, &bookmark.ConnectorName, &bookmark.MangaID, &bookmark.Title, &tagsJSON, &importedAt)
	if err != nil {
		return bookmark, err
	}
	if err := json.Unmarshal([]byte(tagsJSON), &bookmark.Tags); err != nil {
		return bookmark, fmt.Errorf("decode bookmark tags: %w", err)
	}
	bookmark.ImportedAt = time.Unix(importedAt, 0).UTC()
	return bookmark, nil
}

func (s *Store) RecordReadingProgress(ctx context.Context, connector, mangaID, chapterID, titleKey, chapterTitle string) error {
	return s.RecordReadingProgressAtPage(ctx, connector, mangaID, chapterID, titleKey, chapterTitle, 1)
}

func (s *Store) CompleteReadingProgress(ctx context.Context, connector, mangaID, chapterID, titleKey, chapterTitle string) error {
	return s.CompleteReadingProgressAtPage(ctx, connector, mangaID, chapterID, titleKey, chapterTitle, 1)
}

func (s *Store) RecordReadingProgressAtPage(ctx context.Context, connector, mangaID, chapterID, titleKey, chapterTitle string, page int) error {
	return s.setReadingProgress(ctx, connector, mangaID, chapterID, titleKey, chapterTitle, page, ReadingStatusStarted)
}

func (s *Store) CompleteReadingProgressAtPage(ctx context.Context, connector, mangaID, chapterID, titleKey, chapterTitle string, page int) error {
	return s.setReadingProgress(ctx, connector, mangaID, chapterID, titleKey, chapterTitle, page, ReadingStatusRead)
}

func (s *Store) setReadingProgress(ctx context.Context, connector, mangaID, chapterID, titleKey, chapterTitle string, page int, status string) error {
	connector = strings.TrimSpace(connector)
	mangaID = strings.TrimSpace(mangaID)
	chapterID = strings.TrimSpace(chapterID)
	titleKey = strings.TrimSpace(titleKey)
	chapterTitle = strings.TrimSpace(chapterTitle)
	if page < 1 {
		page = 1
	}
	if connector == "" || mangaID == "" || (chapterID == "" && titleKey == "") || chapterTitle == "" || (status != ReadingStatusStarted && status != ReadingStatusRead) {
		return errors.New("connector, manga ID, chapter ID or title key, and chapter title are required")
	}
	if status == ReadingStatusRead {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		readAt := time.Now().UTC().Unix()
		result, err := tx.ExecContext(ctx, `UPDATE reading_progress SET chapter_title=?,status='read',page_number=?,updated_at=?
WHERE connector=? AND manga_id=? AND chapter_id=? AND title_key=?`, chapterTitle, page, readAt, connector, mangaID, chapterID, titleKey)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return errors.New("chapter must be started before it can be marked read")
		}
		if err := saveChapterReadState(ctx, tx, connector, mangaID, chapterID, titleKey, chapterTitle, readAt); err != nil {
			return err
		}
		return tx.Commit()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO reading_progress(connector,manga_id,chapter_id,title_key,chapter_title,status,page_number,updated_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id) DO UPDATE SET chapter_id=excluded.chapter_id,title_key=excluded.title_key,chapter_title=excluded.chapter_title,page_number=excluded.page_number,
status=CASE WHEN reading_progress.status='read' AND reading_progress.chapter_id=excluded.chapter_id AND reading_progress.title_key=excluded.title_key THEN 'read' ELSE excluded.status END,
updated_at=excluded.updated_at`, connector, mangaID, chapterID, titleKey, chapterTitle, status, page, time.Now().UTC().Unix())
	return err
}

func (s *Store) SetChapterReadState(ctx context.Context, connector, mangaID, chapterID, titleKey, chapterTitle string, read bool) error {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	chapterID = strings.TrimSpace(chapterID)
	titleKey = strings.TrimSpace(titleKey)
	chapterTitle = strings.TrimSpace(chapterTitle)
	if connector == "" || mangaID == "" || titleKey == "" || chapterTitle == "" {
		return errors.New("connector, manga ID, title key, and chapter title are required")
	}
	if !read {
		_, err := s.db.ExecContext(ctx, `DELETE FROM chapter_read_states WHERE connector=? AND manga_id=? AND title_key=?`, connector, mangaID, titleKey)
		return err
	}
	return saveChapterReadState(ctx, s.db, connector, mangaID, chapterID, titleKey, chapterTitle, time.Now().UTC().Unix())
}

type sqlExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func saveChapterReadState(ctx context.Context, db sqlExecer, connector, mangaID, chapterID, titleKey, chapterTitle string, readAt int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO chapter_read_states(connector,manga_id,title_key,chapter_id,chapter_title,read_at)
VALUES(?,?,?,?,?,?) ON CONFLICT(connector,manga_id,title_key) DO UPDATE SET chapter_id=excluded.chapter_id,chapter_title=excluded.chapter_title,read_at=excluded.read_at`, connector, mangaID, titleKey, chapterID, chapterTitle, readAt)
	return err
}

func (s *Store) ListChapterReadTitleKeys(ctx context.Context, connector, mangaID string) (map[string]bool, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	rows, err := s.db.QueryContext(ctx, `SELECT title_key FROM chapter_read_states WHERE connector=? AND manga_id=?`, connector, mangaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	read := make(map[string]bool)
	for rows.Next() {
		var titleKey string
		if err := rows.Scan(&titleKey); err != nil {
			return nil, err
		}
		read[titleKey] = true
	}
	return read, rows.Err()
}

func (s *Store) GetReadingProgress(ctx context.Context, connector, mangaID string) (ReadingProgress, bool, error) {
	var progress ReadingProgress
	var updatedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT connector,manga_id,chapter_id,title_key,chapter_title,status,page_number,updated_at FROM reading_progress WHERE connector=? AND manga_id=?`, connector, mangaID).
		Scan(&progress.Connector, &progress.MangaID, &progress.ChapterID, &progress.TitleKey, &progress.ChapterTitle, &progress.Status, &progress.Page, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return progress, false, nil
	}
	if err != nil {
		return progress, false, err
	}
	if updatedAt > 0 {
		progress.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	}
	return progress, true, nil
}

func (s *Store) ClearReadingProgress(ctx context.Context, connector, mangaID string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM reading_progress WHERE connector=? AND manga_id=?`, connector, mangaID)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

func (s *Store) ScanStatus(ctx context.Context) (ScanStatus, error) {
	var status ScanStatus
	var started, updated sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT state,checked,total,supported,queued,errors,unsupported,deferred,rate_limit_skipped,oneshot_skipped,started_at,updated_at,last_error FROM scan_status WHERE singleton=1`).
		Scan(&status.State, &status.Checked, &status.Total, &status.Supported, &status.Queued, &status.Errors, &status.Unsupported, &status.Deferred, &status.RateLimitSkipped, &status.OneshotSkipped, &started, &updated, &status.LastError)
	if err != nil {
		return status, err
	}
	if started.Valid {
		status.StartedAt = time.Unix(started.Int64, 0).UTC()
	}
	if updated.Valid {
		status.UpdatedAt = time.Unix(updated.Int64, 0).UTC()
	}
	return status, nil
}

func (s *Store) SaveScanStatus(ctx context.Context, status ScanStatus) error {
	now := time.Now().UTC().Unix()
	var started any
	if !status.StartedAt.IsZero() {
		started = status.StartedAt.UTC().Unix()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE scan_status SET state=?,checked=?,total=?,supported=?,queued=?,errors=?,unsupported=?,deferred=?,rate_limit_skipped=?,oneshot_skipped=?,started_at=?,updated_at=?,last_error=? WHERE singleton=1`,
		status.State, status.Checked, status.Total, status.Supported, status.Queued, status.Errors, status.Unsupported, status.Deferred, status.RateLimitSkipped, status.OneshotSkipped, started, now, status.LastError)
	return err
}

func (s *Store) RecordConnectorOutcome(ctx context.Context, connector, outcome, category string) error {
	if connector == "" {
		return errors.New("connector ID is empty")
	}
	if outcome != "error" && outcome != "ok" {
		return fmt.Errorf("unsupported connector outcome %q", outcome)
	}
	if category == "" {
		category = outcome
	}
	now := time.Now().UTC().Unix()
	_, err := s.db.ExecContext(ctx, `INSERT INTO connector_outcomes(connector,outcome,category,count,last_at)
VALUES(?,?,?,1,?) ON CONFLICT(connector,outcome,category) DO UPDATE SET count=count+1,last_at=excluded.last_at`, connector, outcome, category, now)
	return err
}

func (s *Store) ConnectorOutcomes(ctx context.Context) ([]ConnectorOutcome, error) {
	category := `CASE
WHEN lower(category) LIKE 'no page images found%' THEN 'no page images found'
WHEN category GLOB '[1-5][0-9][0-9]' THEN 'legacy numeric error (pre-fix)'
WHEN lower(category) LIKE 'http status %' THEN substr(category,13)
ELSE category END`
	rows, err := s.db.QueryContext(ctx, `SELECT connector,outcome,`+category+`,sum(count),max(last_at)
FROM connector_outcomes
GROUP BY connector,outcome,`+category+`
ORDER BY connector,outcome,max(last_at) DESC,`+category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	outcomes := make([]ConnectorOutcome, 0)
	for rows.Next() {
		var outcome ConnectorOutcome
		var lastAt int64
		if err := rows.Scan(&outcome.Connector, &outcome.Outcome, &outcome.Category, &outcome.Count, &lastAt); err != nil {
			return nil, err
		}
		outcome.LastAt = time.Unix(lastAt, 0).UTC()
		outcomes = append(outcomes, outcome)
	}
	return outcomes, rows.Err()
}

func (s *Store) ActiveConnectorCooldowns(ctx context.Context, now time.Time) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT connector,skip_until FROM connector_cooldowns WHERE skip_until>?`, now.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cooldowns := make(map[string]time.Time)
	for rows.Next() {
		var connector string
		var until int64
		if err := rows.Scan(&connector, &until); err != nil {
			return nil, err
		}
		cooldowns[connector] = time.Unix(until, 0).UTC()
	}
	return cooldowns, rows.Err()
}

func (s *Store) SetConnectorCooldown(ctx context.Context, connector string, until time.Time, lastError string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO connector_cooldowns(connector,skip_until,last_error,updated_at) VALUES(?,?,?,?)
ON CONFLICT(connector) DO UPDATE SET skip_until=excluded.skip_until,last_error=excluded.last_error,updated_at=excluded.updated_at`,
		connector, until.UTC().Unix(), lastError, time.Now().UTC().Unix())
	return err
}

func (s *Store) ClearConnectorCooldown(ctx context.Context, connector string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM connector_cooldowns WHERE connector=?`, connector)
	return err
}

func (s *Store) ResetConnectorScanState(ctx context.Context, connector string) (int64, error) {
	connector = strings.TrimSpace(connector)
	if connector == "" {
		return 0, errors.New("connector is required to reset scan state")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM bookmark_scan_attempts WHERE connector=?`, connector)
	if err != nil {
		return 0, err
	}
	cleared, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM connector_cooldowns WHERE connector=?`, connector); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return cleared, nil
}

func (s *Store) ConnectorRetryHours(ctx context.Context) (int, bool, error) {
	var hours int
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key='connector_retry_hours'`).Scan(&hours)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return hours, err == nil, err
}

func (s *Store) SetConnectorRetryHours(ctx context.Context, hours int) error {
	if hours < 0 {
		return errors.New("connector retry hours cannot be negative")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES('connector_retry_hours',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, hours); err != nil {
		return err
	}
	if hours == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM connector_cooldowns`); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE connector_cooldowns SET skip_until=updated_at+?`, hours*60*60); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) RateLimitSkipHours(ctx context.Context) (int, bool, error) {
	var hours int
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key='rate_limit_skip_hours'`).Scan(&hours)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return hours, err == nil, err
}

func (s *Store) SetRateLimitSkipHours(ctx context.Context, hours int) error {
	if hours < 0 || hours > 24*365 {
		return errors.New("rate-limit skip hours must be between 0 and 8760")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES('rate_limit_skip_hours',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, hours)
	return err
}

func (s *Store) MaxConcurrentDownloads(ctx context.Context) (int, bool, error) {
	var limit int
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key='max_concurrent_downloads'`).Scan(&limit)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return limit, err == nil, err
}

func (s *Store) SetMaxConcurrentDownloads(ctx context.Context, limit int) error {
	if limit < MinMaxConcurrentDownloads || limit > MaxMaxConcurrentDownloads {
		return fmt.Errorf("maximum concurrent downloads must be between %d and %d", MinMaxConcurrentDownloads, MaxMaxConcurrentDownloads)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES('max_concurrent_downloads',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, limit)
	return err
}

func (s *Store) RecentBookmarkScanAttempts(ctx context.Context, since time.Time) ([]BookmarkScanAttempt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT connector,manga_id,checked_at FROM bookmark_scan_attempts WHERE checked_at>=? ORDER BY checked_at DESC`, since.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	attempts := make([]BookmarkScanAttempt, 0)
	for rows.Next() {
		var attempt BookmarkScanAttempt
		var checkedAt int64
		if err := rows.Scan(&attempt.Connector, &attempt.MangaID, &checkedAt); err != nil {
			return nil, err
		}
		attempt.CheckedAt = time.Unix(checkedAt, 0).UTC()
		attempts = append(attempts, attempt)
	}
	return attempts, rows.Err()
}

func (s *Store) RecordBookmarkScanAttempt(ctx context.Context, connector, mangaID string, checkedAt time.Time) error {
	if strings.TrimSpace(connector) == "" || strings.TrimSpace(mangaID) == "" {
		return errors.New("connector and manga ID are required for a scan attempt")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO bookmark_scan_attempts(connector,manga_id,checked_at) VALUES(?,?,?)
ON CONFLICT(connector,manga_id) DO UPDATE SET checked_at=excluded.checked_at`, connector, mangaID, checkedAt.UTC().Unix())
	return err
}

func (s *Store) ChapterState(ctx context.Context, connector, mangaID, chapterID, language string) (state, path string, found bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT state,download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, connector, mangaID, chapterID, language).Scan(&state, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return state, path, true, nil
}

func (s *Store) HasBookmarkBaseline(ctx context.Context, connector, mangaID string) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM bookmark_scan_baselines WHERE connector=? AND manga_id=?`, connector, mangaID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) MarkBookmarkBaseline(ctx context.Context, connector, mangaID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO bookmark_scan_baselines(connector,manga_id,initialized_at) VALUES(?,?,?)`, connector, mangaID, time.Now().UTC().Unix())
	return err
}

func (s *Store) SaveChapter(ctx context.Context, connector, mangaID, chapterID, title, language, state, path, failure string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO chapters(connector,manga_id,chapter_id,title,language,state,download_path,error,updated_at)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id,chapter_id,language) DO UPDATE SET title=excluded.title,state=excluded.state,download_path=excluded.download_path,error=excluded.error,updated_at=excluded.updated_at`,
		connector, mangaID, chapterID, title, language, state, path, failure, time.Now().UTC().Unix())
	return err
}

func (s *Store) NextQueuedChapterAfter(ctx context.Context, lastConnector string) (ChapterQueueItem, bool, error) {
	var item ChapterQueueItem
	var updatedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT c.connector,c.manga_id,b.title,c.chapter_id,c.title,c.language,c.state,c.error,c.updated_at
FROM chapters c JOIN bookmarks b ON b.connector=c.connector AND b.manga_id=c.manga_id
WHERE c.state='queued'
ORDER BY CASE WHEN ?='' OR c.connector>? THEN 0 ELSE 1 END,c.connector,c.updated_at,c.manga_id,c.chapter_id
LIMIT 1`, lastConnector, lastConnector).
		Scan(&item.Connector, &item.MangaID, &item.MangaTitle, &item.ChapterID, &item.Title, &item.Language, &item.State, &item.Error, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return item, false, nil
	}
	if err != nil {
		return item, false, err
	}
	item.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	return item, true, nil
}

// ClaimNextQueuedChapterAfter atomically claims work from the connector with
// the largest pending backlog, then advances the connector cursor on ties.
// A source with another active chapter is skipped so concurrency stays spread
// across distinct connectors.
func (s *Store) ClaimNextQueuedChapterAfter(ctx context.Context, lastConnector string, activeConnectors []string) (ChapterQueueItem, bool, error) {
	var item ChapterQueueItem
	query := `WITH backlog AS (
SELECT connector,count(*) AS queued_count FROM chapters WHERE state='queued' GROUP BY connector
)
SELECT c.connector,c.manga_id,b.title,c.chapter_id,c.title,c.language,c.state,c.error,c.updated_at
FROM chapters c JOIN bookmarks b ON b.connector=c.connector AND b.manga_id=c.manga_id
JOIN backlog q ON q.connector=c.connector
WHERE c.state='queued'`
	args := make([]any, 0, len(activeConnectors)+2)
	if len(activeConnectors) > 0 {
		placeholders := make([]string, len(activeConnectors))
		for index, connector := range activeConnectors {
			placeholders[index] = "?"
			args = append(args, connector)
		}
		query += ` AND c.connector NOT IN (` + strings.Join(placeholders, ",") + `)`
	}
	query += ` ORDER BY q.queued_count DESC,
CASE WHEN ?='' OR c.connector>? THEN 0 ELSE 1 END,c.connector,c.manga_id COLLATE NOCASE,c.title COLLATE CHAPTERNATURALNOCASE,c.language,c.updated_at,c.chapter_id LIMIT 1`
	args = append(args, lastConnector, lastConnector)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return item, false, err
	}
	defer tx.Rollback()
	var updatedAt int64
	err = tx.QueryRowContext(ctx, query, args...).Scan(&item.Connector, &item.MangaID, &item.MangaTitle, &item.ChapterID, &item.Title, &item.Language, &item.State, &item.Error, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return item, false, nil
	}
	if err != nil {
		return item, false, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE chapters SET state='downloading',error='',updated_at=? WHERE connector=? AND manga_id=? AND chapter_id=? AND language=? AND state='queued'`, time.Now().UTC().Unix(), item.Connector, item.MangaID, item.ChapterID, item.Language)
	if err != nil {
		return item, false, err
	}
	claimed, err := result.RowsAffected()
	if err != nil {
		return item, false, err
	}
	if claimed != 1 {
		return ChapterQueueItem{}, false, nil
	}
	if err := tx.Commit(); err != nil {
		return ChapterQueueItem{}, false, err
	}
	item.State = "downloading"
	item.Error = ""
	item.UpdatedAt = time.Now().UTC()
	return item, true, nil
}

func (s *Store) RequeueInterruptedDownloads(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE chapters SET state='queued',error='',updated_at=? WHERE state='downloading'`, time.Now().UTC().Unix())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) RetryFailedChapter(ctx context.Context, connector, mangaID, chapterID string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE chapters SET state='queued',error='',updated_at=?
WHERE connector=? AND manga_id=? AND chapter_id=? AND state='error'`, time.Now().UTC().Unix(), connector, mangaID, chapterID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

func (s *Store) SearchDownloadQueue(ctx context.Context, query string, limit, offset int) ([]ChapterQueueItem, int, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	query = strings.TrimSpace(query)
	where := `WHERE c.state IN ('queued','downloading','error') AND (?='' OR instr(lower(b.title),lower(?))>0 OR instr(lower(c.title),lower(?))>0 OR instr(lower(c.connector),lower(?))>0 OR instr(lower(c.language),lower(?))>0 OR instr(lower(c.error),lower(?))>0)`
	args := []any{query, query, query, query, query, query}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM chapters c JOIN bookmarks b ON b.connector=c.connector AND b.manga_id=c.manga_id `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	queryRows, err := s.db.QueryContext(ctx, `SELECT c.connector,c.manga_id,b.title,c.chapter_id,c.title,c.language,c.state,c.error,c.updated_at
FROM chapters c JOIN bookmarks b ON b.connector=c.connector AND b.manga_id=c.manga_id `+where+`
ORDER BY CASE c.state WHEN 'downloading' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END,c.updated_at DESC,b.title COLLATE NOCASE,c.title COLLATE CHAPTERNATURALNOCASE
LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer queryRows.Close()
	items := make([]ChapterQueueItem, 0, limit)
	for queryRows.Next() {
		var item ChapterQueueItem
		var updatedAt int64
		if err := queryRows.Scan(&item.Connector, &item.MangaID, &item.MangaTitle, &item.ChapterID, &item.Title, &item.Language, &item.State, &item.Error, &updatedAt); err != nil {
			return nil, 0, err
		}
		item.UpdatedAt = time.Unix(updatedAt, 0).UTC()
		items = append(items, item)
	}
	return items, total, queryRows.Err()
}

func (s *Store) CurrentDownloadingChapter(ctx context.Context) (ChapterQueueItem, bool, error) {
	var item ChapterQueueItem
	var updatedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT c.connector,c.manga_id,b.title,c.chapter_id,c.title,c.language,c.state,c.error,c.updated_at
FROM chapters c JOIN bookmarks b ON b.connector=c.connector AND b.manga_id=c.manga_id
WHERE c.state='downloading' ORDER BY c.updated_at DESC LIMIT 1`).Scan(
		&item.Connector, &item.MangaID, &item.MangaTitle, &item.ChapterID, &item.Title, &item.Language, &item.State, &item.Error, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ChapterQueueItem{}, false, nil
	}
	if err != nil {
		return ChapterQueueItem{}, false, err
	}
	item.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	return item, true, nil
}

func (s *Store) ListDownloadingChapters(ctx context.Context) ([]ChapterQueueItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.connector,c.manga_id,b.title,c.chapter_id,c.title,c.language,c.state,c.error,c.updated_at
FROM chapters c JOIN bookmarks b ON b.connector=c.connector AND b.manga_id=c.manga_id
WHERE c.state='downloading' ORDER BY c.updated_at,c.connector,c.manga_id,c.chapter_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ChapterQueueItem, 0)
	for rows.Next() {
		var item ChapterQueueItem
		var updatedAt int64
		if err := rows.Scan(&item.Connector, &item.MangaID, &item.MangaTitle, &item.ChapterID, &item.Title, &item.Language, &item.State, &item.Error, &updatedAt); err != nil {
			return nil, err
		}
		item.UpdatedAt = time.Unix(updatedAt, 0).UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) QueueCounts(ctx context.Context) (ChapterQueueCounts, error) {
	var counts ChapterQueueCounts
	err := s.db.QueryRowContext(ctx, `SELECT
coalesce(sum(CASE WHEN state='queued' THEN 1 ELSE 0 END),0),
coalesce(sum(CASE WHEN state='downloading' THEN 1 ELSE 0 END),0),
coalesce(sum(CASE WHEN state='error' THEN 1 ELSE 0 END),0)
FROM chapters`).Scan(&counts.Pending, &counts.Downloading, &counts.Failed)
	return counts, err
}

func (s *Store) QueueByConnector(ctx context.Context) ([]ChapterQueueConnectorSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT connector,
sum(CASE WHEN state='queued' THEN 1 ELSE 0 END),
count(DISTINCT CASE WHEN state='queued' THEN manga_id END),
sum(CASE WHEN state='downloading' THEN 1 ELSE 0 END)
FROM chapters WHERE state IN ('queued','downloading')
GROUP BY connector
ORDER BY sum(CASE WHEN state='queued' THEN 1 ELSE 0 END) DESC,connector`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ChapterQueueConnectorSummary, 0)
	for rows.Next() {
		var item ChapterQueueConnectorSummary
		if err := rows.Scan(&item.Connector, &item.QueuedChapters, &item.QueuedTitles, &item.Downloading); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) FailedQueueErrors(ctx context.Context) ([]ChapterQueueFailureGroup, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT connector,error,count(*)
FROM chapters WHERE state='error'
GROUP BY connector,error
ORDER BY count(*) DESC,connector,error`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]ChapterQueueFailureGroup, 0)
	for rows.Next() {
		var group ChapterQueueFailureGroup
		if err := rows.Scan(&group.Connector, &group.Error, &group.Count); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func (s *Store) ListChapterQueueStates(ctx context.Context, connector, mangaID string) (map[string]ChapterQueueState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT chapter_id,state,error,title,language FROM chapters WHERE connector=? AND manga_id=? AND state IN ('queued','downloading','error','skipped')`, connector, mangaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]ChapterQueueState)
	for rows.Next() {
		var chapterID, state, failure, title, language string
		if err := rows.Scan(&chapterID, &state, &failure, &title, &language); err != nil {
			return nil, err
		}
		result[chapterID] = ChapterQueueState{State: state, Error: failure, Title: title, Language: language}
	}
	return result, rows.Err()
}

func (s *Store) ListDownloadedChapterFiles(ctx context.Context) ([]DownloadedChapterFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.connector,d.manga_id,d.title_key,b.title,d.download_path,d.page_count,d.file_size_bytes
FROM downloaded_chapters d JOIN bookmarks b ON b.connector=d.connector AND b.manga_id=d.manga_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make([]DownloadedChapterFile, 0)
	for rows.Next() {
		var file DownloadedChapterFile
		if err := rows.Scan(&file.Connector, &file.MangaID, &file.TitleKey, &file.Title, &file.Path, &file.PageCount, &file.FileSizeBytes); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}

func (s *Store) ListCachedBookmarkChapters(ctx context.Context, query, connector string) ([]CachedBookmarkChapter, error) {
	query = strings.TrimSpace(query)
	like := "%" + query + "%"
	rows, err := s.db.QueryContext(ctx, `SELECT c.connector,c.manga_id,c.chapter_id,c.title,c.language
FROM chapter_cache c JOIN bookmarks b ON b.connector=c.connector AND b.manga_id=c.manga_id
WHERE (? = '' OR b.connector = ?) AND (? = '' OR b.title LIKE ? COLLATE NOCASE OR b.manga_id LIKE ? COLLATE NOCASE)
ORDER BY c.connector,c.manga_id,c.title COLLATE NOCASE,c.chapter_id`, connector, connector, query, like, like)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chapters := make([]CachedBookmarkChapter, 0)
	for rows.Next() {
		var entry CachedBookmarkChapter
		if err := rows.Scan(&entry.Connector, &entry.MangaID, &entry.Chapter.ID, &entry.Chapter.Title, &entry.Chapter.Language); err != nil {
			return nil, err
		}
		chapters = append(chapters, entry)
	}
	return chapters, rows.Err()
}

func (s *Store) RecordDownloadedChapter(ctx context.Context, item ExistingChapter) error {
	now := time.Now().UTC().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,page_count,discovered_at,downloaded_at,file_size_bytes)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id,title_key) DO UPDATE SET title=excluded.title,download_path=excluded.download_path,page_count=CASE WHEN excluded.page_count>0 THEN excluded.page_count ELSE downloaded_chapters.page_count END,downloaded_at=excluded.downloaded_at,file_size_bytes=excluded.file_size_bytes`,
		item.Connector, item.MangaID, item.TitleKey, item.Title, item.Path, item.PageCount, now, downloadedFileTimestamp(item.Path, now), downloadedFileSize(item.Path)); err != nil {
		return err
	}
	if _, _, err := syncCanonicalTitleSourceTx(ctx, tx, item.Connector, item.MangaID); err != nil {
		return err
	}
	return tx.Commit()
}

// ImportExistingArchive records a verified local archive and marks its exact cached chapter downloaded.
// It refuses to replace another archive and atomically prevents a queued worker from claiming the chapter.
func (s *Store) ImportExistingArchive(ctx context.Context, item ExistingChapter, chapterID, language string) error {
	if strings.TrimSpace(item.Connector) == "" || strings.TrimSpace(item.MangaID) == "" || strings.TrimSpace(item.TitleKey) == "" || strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Path) == "" || strings.TrimSpace(chapterID) == "" || strings.TrimSpace(language) == "" || item.PageCount < 1 {
		return errors.New("existing archive import requires a chapter identity, path, and positive page count")
	}
	info, err := os.Stat(item.Path)
	if err != nil {
		return fmt.Errorf("inspect existing archive %q: %w", item.Path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("existing archive %q is not a regular file", item.Path)
	}

	now := time.Now().UTC().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var existingPath string
	err = tx.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.Connector, item.MangaID, item.TitleKey).Scan(&existingPath)
	if err == nil && filepath.Clean(existingPath) != filepath.Clean(item.Path) {
		return ErrExistingChapterPathConflict
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	var state string
	err = tx.QueryRowContext(ctx, `SELECT state FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, item.Connector, item.MangaID, chapterID, language).Scan(&state)
	if err == nil && state == "downloading" {
		return ErrChapterDownloadActive
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if errors.Is(err, sql.ErrNoRows) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chapters(connector,manga_id,chapter_id,title,language,state,download_path,error,updated_at) VALUES(?,?,?,?,?,'downloaded',?,'',?)`, item.Connector, item.MangaID, chapterID, item.Title, language, item.Path, now); err != nil {
			return err
		}
	} else {
		result, err := tx.ExecContext(ctx, `UPDATE chapters SET title=?,state='downloaded',download_path=?,error='',updated_at=? WHERE connector=? AND manga_id=? AND chapter_id=? AND language=? AND state<>'downloading'`, item.Title, item.Path, now, item.Connector, item.MangaID, chapterID, language)
		if err != nil {
			return err
		}
		if affected, err := result.RowsAffected(); err != nil {
			return err
		} else if affected != 1 {
			return ErrChapterDownloadActive
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,page_count,discovered_at,downloaded_at,file_size_bytes)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id,title_key) DO UPDATE SET title=excluded.title,download_path=excluded.download_path,page_count=excluded.page_count,downloaded_at=excluded.downloaded_at,file_size_bytes=excluded.file_size_bytes`,
		item.Connector, item.MangaID, item.TitleKey, item.Title, item.Path, item.PageCount, now, downloadedFileTimestamp(item.Path, now), info.Size()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.syncCanonicalTitleSource(ctx, item.Connector, item.MangaID)
}

func downloadedFileSize(path string) int64 {
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return info.Size()
}

func (s *Store) UpdateDownloadedChapterFileSizes(ctx context.Context, updates []DownloadedChapterFileSize) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `UPDATE downloaded_chapters SET file_size_bytes=? WHERE connector=? AND manga_id=? AND title_key=?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, update := range updates {
		if _, err := stmt.ExecContext(ctx, update.Bytes, update.Connector, update.MangaID, update.TitleKey); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func downloadedFileTimestamp(path string, fallback int64) int64 {
	if path == "" {
		return fallback
	}
	info, err := os.Stat(path)
	if err != nil {
		return fallback
	}
	return info.ModTime().UTC().Unix()
}

func (s *Store) UpdateDownloadedChapterPageCount(ctx context.Context, connector, mangaID, titleKey string, pageCount int) error {
	if connector == "" || mangaID == "" || titleKey == "" || pageCount < 1 {
		return errors.New("connector, manga ID, title key, and a positive page count are required")
	}
	result, err := s.db.ExecContext(ctx, `UPDATE downloaded_chapters SET page_count=? WHERE connector=? AND manga_id=? AND title_key=?`, pageCount, connector, mangaID, titleKey)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// UpdateDownloadedChapterArchiveStats updates only archive-derived metadata for
// exact downloaded-file records. It leaves the download timestamp and reading
// history untouched, and refreshes canonical source summaries in the same
// transaction.
func (s *Store) UpdateDownloadedChapterArchiveStats(ctx context.Context, updates []DownloadedChapterArchiveStats) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	updatedSources := make(map[string]struct{})
	for _, update := range updates {
		if update.Connector == "" || update.MangaID == "" || update.TitleKey == "" || update.Path == "" || update.PageCount < 1 || update.FileSizeBytes < 0 {
			return errors.New("archive stats require a chapter identity, path, positive page count, and non-negative size")
		}
		result, err := tx.ExecContext(ctx, `UPDATE downloaded_chapters SET page_count=?,file_size_bytes=? WHERE connector=? AND manga_id=? AND title_key=? AND download_path=?`,
			update.PageCount, update.FileSizeBytes, update.Connector, update.MangaID, update.TitleKey, update.Path)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 0 {
			return sql.ErrNoRows
		}
		updatedSources[update.Connector+"\x00"+update.MangaID] = struct{}{}
	}
	for key := range updatedSources {
		separator := strings.IndexByte(key, 0)
		connector, mangaID := key[:separator], key[separator+1:]
		if _, _, err := syncCanonicalTitleSourceTx(ctx, tx, connector, mangaID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type CachedChapter struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Number   string `json:"number,omitempty"`
	Language string `json:"language"`
}

func (s *Store) ReplaceChapterCache(ctx context.Context, connector, mangaID string, chapters []CachedChapter) error {
	if connector == "" || mangaID == "" {
		return errors.New("connector and manga ID are required for chapter cache")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chapter_cache WHERE connector=? AND manga_id=?`, connector, mangaID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO chapter_cache(connector,manga_id,chapter_id,title,chapter_number,language,checked_at) VALUES(?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	checkedAt := time.Now().UTC().Unix()
	for _, chapter := range chapters {
		if chapter.ID == "" || strings.TrimSpace(chapter.Title) == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, connector, mangaID, chapter.ID, chapter.Title, chapter.Number, chapter.Language, checkedAt); err != nil {
			return err
		}
	}
	if _, _, err := syncCanonicalTitleSourceTx(ctx, tx, connector, mangaID); err != nil {
		return fmt.Errorf("update canonical title source after chapter refresh: %w", err)
	}
	return tx.Commit()
}

func (s *Store) ListCachedChapters(ctx context.Context, connector, mangaID string) ([]CachedChapter, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT chapter_id,title,chapter_number,language FROM chapter_cache WHERE connector=? AND manga_id=? ORDER BY title COLLATE NOCASE,language,chapter_id`, connector, mangaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chapters := make([]CachedChapter, 0)
	for rows.Next() {
		var chapter CachedChapter
		if err := rows.Scan(&chapter.ID, &chapter.Title, &chapter.Number, &chapter.Language); err != nil {
			return nil, err
		}
		chapters = append(chapters, chapter)
	}
	return chapters, rows.Err()
}

func (s *Store) ListDownloadedChapters(ctx context.Context, connector, mangaID string) ([]DownloadedChapter, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT connector,manga_id,title_key,title,download_path,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? ORDER BY title_key COLLATE NOCASE`, connector, mangaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chapters := make([]DownloadedChapter, 0)
	for rows.Next() {
		var chapter DownloadedChapter
		if err := rows.Scan(&chapter.Connector, &chapter.MangaID, &chapter.TitleKey, &chapter.Title, &chapter.Path, &chapter.PageCount); err != nil {
			return nil, err
		}
		if _, err := os.Stat(chapter.Path); err == nil {
			chapters = append(chapters, chapter)
		} else if errors.Is(err, os.ErrNotExist) {
			continue
		} else {
			return nil, err
		}
	}
	return chapters, rows.Err()
}

func (s *Store) GetDownloadedChapter(ctx context.Context, connector, mangaID, titleKey string) (DownloadedChapter, error) {
	var chapter DownloadedChapter
	err := s.db.QueryRowContext(ctx, `SELECT connector,manga_id,title_key,title,download_path,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, connector, mangaID, titleKey).
		Scan(&chapter.Connector, &chapter.MangaID, &chapter.TitleKey, &chapter.Title, &chapter.Path, &chapter.PageCount)
	if err != nil {
		return chapter, err
	}
	if _, err := os.Stat(chapter.Path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, connector, mangaID, titleKey)
			return DownloadedChapter{}, os.ErrNotExist
		}
		return DownloadedChapter{}, err
	}
	return chapter, nil
}

// RekeyDownloadedChapters updates downloaded chapter keys and their saved read markers.
func (s *Store) RekeyDownloadedChapters(ctx context.Context, canonicalize func(connector, mangaID, mangaTitle, title string) (string, string)) error {
	type rekey struct {
		connector  string
		mangaID    string
		mangaTitle string
		oldKey     string
		title      string
		newTitle   string
		newKey     string
	}
	type readStateRekey struct {
		rekey
		chapterID string
		readAt    int64
	}
	readRekeys := func(query string) ([]rekey, error) {
		rows, err := s.db.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := make([]rekey, 0)
		for rows.Next() {
			var item rekey
			if err := rows.Scan(&item.connector, &item.mangaID, &item.mangaTitle, &item.oldKey, &item.title); err != nil {
				return nil, err
			}
			item.newTitle, item.newKey = canonicalize(item.connector, item.mangaID, item.mangaTitle, item.title)
			if item.newTitle != "" && item.newKey != "" && (item.newKey != item.oldKey || item.newTitle != item.title) {
				items = append(items, item)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return items, nil
	}
	downloadedItems, err := readRekeys(`SELECT d.connector,d.manga_id,coalesce(b.title,''),d.title_key,d.title
FROM downloaded_chapters d LEFT JOIN bookmarks b ON b.connector=d.connector AND b.manga_id=d.manga_id`)
	if err != nil {
		return err
	}
	progressItems, err := readRekeys(`SELECT p.connector,p.manga_id,coalesce(b.title,''),p.title_key,p.chapter_title
FROM reading_progress p LEFT JOIN bookmarks b ON b.connector=p.connector AND b.manga_id=p.manga_id`)
	if err != nil {
		return err
	}
	readStateRows, err := s.db.QueryContext(ctx, `SELECT r.connector,r.manga_id,coalesce(b.title,''),r.title_key,r.chapter_title,r.chapter_id,r.read_at
FROM chapter_read_states r LEFT JOIN bookmarks b ON b.connector=r.connector AND b.manga_id=r.manga_id`)
	if err != nil {
		return err
	}
	readStateItems := make([]readStateRekey, 0)
	for readStateRows.Next() {
		var item readStateRekey
		if err := readStateRows.Scan(&item.connector, &item.mangaID, &item.mangaTitle, &item.oldKey, &item.title, &item.chapterID, &item.readAt); err != nil {
			_ = readStateRows.Close()
			return err
		}
		item.newTitle, item.newKey = canonicalize(item.connector, item.mangaID, item.mangaTitle, item.title)
		if item.newTitle != "" && item.newKey != "" && (item.newKey != item.oldKey || item.newTitle != item.title) {
			readStateItems = append(readStateItems, item)
		}
	}
	if err := readStateRows.Err(); err != nil {
		_ = readStateRows.Close()
		return err
	}
	if err := readStateRows.Close(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range downloadedItems {
		if item.newKey == item.oldKey {
			if _, err := tx.ExecContext(ctx, `UPDATE downloaded_chapters SET title=? WHERE connector=? AND manga_id=? AND title_key=?`,
				item.newTitle, item.connector, item.mangaID, item.oldKey); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,page_count,discovered_at,downloaded_at,file_size_bytes)
SELECT connector,manga_id,?,?,download_path,page_count,discovered_at,downloaded_at,file_size_bytes FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`,
			item.newKey, item.newTitle, item.connector, item.mangaID, item.oldKey); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.connector, item.mangaID, item.oldKey); err != nil {
			return err
		}
	}
	for _, item := range progressItems {
		if _, err := tx.ExecContext(ctx, `UPDATE reading_progress SET title_key=?,chapter_title=? WHERE connector=? AND manga_id=?`,
			item.newKey, item.newTitle, item.connector, item.mangaID); err != nil {
			return err
		}
	}
	for _, item := range readStateItems {
		if item.newKey == item.oldKey {
			if _, err := tx.ExecContext(ctx, `UPDATE chapter_read_states SET chapter_title=? WHERE connector=? AND manga_id=? AND title_key=?`,
				item.newTitle, item.connector, item.mangaID, item.oldKey); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO chapter_read_states(connector,manga_id,title_key,chapter_id,chapter_title,read_at)
VALUES(?,?,?,?,?,?) ON CONFLICT(connector,manga_id,title_key) DO UPDATE SET
chapter_id=CASE WHEN excluded.read_at>chapter_read_states.read_at THEN excluded.chapter_id ELSE chapter_read_states.chapter_id END,
chapter_title=CASE WHEN excluded.read_at>chapter_read_states.read_at THEN excluded.chapter_title ELSE chapter_read_states.chapter_title END,
read_at=MAX(excluded.read_at,chapter_read_states.read_at)`,
			item.connector, item.mangaID, item.newKey, item.chapterID, item.newTitle, item.readAt); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chapter_read_states WHERE connector=? AND manga_id=? AND title_key=?`, item.connector, item.mangaID, item.oldKey); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func hashBytes(data []byte) []byte {
	// Import source files are small and the digest avoids retaining a second JSON copy.
	sum := sha256.Sum256(data)
	return sum[:]
}
