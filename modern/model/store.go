package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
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
	State       string    `json:"state"`
	Checked     int       `json:"checked"`
	Total       int       `json:"total"`
	Supported   int       `json:"supported"`
	Queued      int       `json:"queued"`
	Errors      int       `json:"errors"`
	Unsupported int       `json:"unsupported"`
	StartedAt   time.Time `json:"startedAt,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure database: %w", err)
	}
	if err := store.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS bookmarks (
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  connector_name TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  imported_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id)
);
CREATE INDEX IF NOT EXISTS idx_bookmarks_title ON bookmarks(title COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_bookmarks_connector ON bookmarks(connector);
CREATE TABLE IF NOT EXISTS scan_status (
  singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
  state TEXT NOT NULL DEFAULT 'idle',
  checked INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
	 supported INTEGER NOT NULL DEFAULT 0,
  queued INTEGER NOT NULL DEFAULT 0,
  errors INTEGER NOT NULL DEFAULT 0,
  unsupported INTEGER NOT NULL DEFAULT 0,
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
  discovered_at INTEGER NOT NULL,
  PRIMARY KEY (connector, manga_id, title_key),
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS imports (
  source TEXT PRIMARY KEY,
  content_hash BLOB NOT NULL,
  imported_at INTEGER NOT NULL,
  bookmark_count INTEGER NOT NULL
);`)
	if err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	for _, column := range []string{"supported", "unsupported"} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE scan_status ADD COLUMN `+column+` INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("add scan %s counter: %w", column, err)
		}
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
VALUES(?,?,?,?,?) ON CONFLICT(connector,manga_id) DO UPDATE SET connector_name=excluded.connector_name,title=excluded.title`)
	if err != nil {
		return 0, false, err
	}
	defer stmt.Close()
	for _, bookmark := range bookmarks {
		if _, err := stmt.ExecContext(ctx, bookmark.Connector, bookmark.MangaID, bookmark.ConnectorName, bookmark.Title, now); err != nil {
			return 0, false, fmt.Errorf("import %s/%s: %w", bookmark.Connector, bookmark.MangaID, err)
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
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,discovered_at)
VALUES(?,?,?,?,?,?) ON CONFLICT(connector,manga_id,title_key) DO UPDATE SET title=excluded.title,download_path=excluded.download_path`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	now := time.Now().UTC().Unix()
	inserted := 0
	for _, item := range entries {
		result, err := stmt.ExecContext(ctx, item.Connector, item.MangaID, item.TitleKey, item.Title, item.Path, now)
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
	where := `WHERE (? = '' OR connector = ?) AND (? = '' OR title LIKE ? COLLATE NOCASE OR manga_id LIKE ? COLLATE NOCASE)`
	like := "%" + query + "%"
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM bookmarks `+where, connector, connector, query, like, like).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT connector,connector_name,manga_id,title,imported_at FROM bookmarks `+where+` ORDER BY title COLLATE NOCASE,connector LIMIT ? OFFSET ?`, connector, connector, query, like, like, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]Bookmark, 0, limit)
	for rows.Next() {
		var item Bookmark
		var importedAt int64
		if err := rows.Scan(&item.Connector, &item.ConnectorName, &item.MangaID, &item.Title, &importedAt); err != nil {
			return nil, 0, err
		}
		item.ImportedAt = time.Unix(importedAt, 0).UTC()
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (s *Store) ScanStatus(ctx context.Context) (ScanStatus, error) {
	var status ScanStatus
	var started, updated sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT state,checked,total,supported,queued,errors,unsupported,started_at,updated_at,last_error FROM scan_status WHERE singleton=1`).
		Scan(&status.State, &status.Checked, &status.Total, &status.Supported, &status.Queued, &status.Errors, &status.Unsupported, &started, &updated, &status.LastError)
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
	_, err := s.db.ExecContext(ctx, `UPDATE scan_status SET state=?,checked=?,total=?,supported=?,queued=?,errors=?,unsupported=?,started_at=?,updated_at=?,last_error=? WHERE singleton=1`,
		status.State, status.Checked, status.Total, status.Supported, status.Queued, status.Errors, status.Unsupported, started, now, status.LastError)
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

func (s *Store) RecordDownloadedChapter(ctx context.Context, item ExistingChapter) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,discovered_at)
VALUES(?,?,?,?,?,?) ON CONFLICT(connector,manga_id,title_key) DO UPDATE SET title=excluded.title,download_path=excluded.download_path`,
		item.Connector, item.MangaID, item.TitleKey, item.Title, item.Path, time.Now().UTC().Unix())
	return err
}

func (s *Store) RekeyDownloadedChapters(ctx context.Context, keyFor func(connector, title string) string) error {
	rows, err := s.db.QueryContext(ctx, `SELECT connector,manga_id,title_key,title,download_path FROM downloaded_chapters`)
	if err != nil {
		return err
	}
	type rekey struct {
		connector string
		mangaID   string
		oldKey    string
		title     string
		path      string
		newKey    string
	}
	items := make([]rekey, 0)
	for rows.Next() {
		var item rekey
		if err := rows.Scan(&item.connector, &item.mangaID, &item.oldKey, &item.title, &item.path); err != nil {
			_ = rows.Close()
			return err
		}
		item.newKey = keyFor(item.connector, item.title)
		if item.newKey != "" && item.newKey != item.oldKey {
			items = append(items, item)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range items {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,discovered_at)
SELECT connector,manga_id,?,title,download_path,discovered_at FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`,
			item.newKey, item.connector, item.mangaID, item.oldKey); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.connector, item.mangaID, item.oldKey); err != nil {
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
