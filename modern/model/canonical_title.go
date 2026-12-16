package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrCanonicalTitleSourceActive = errors.New("canonical title source has an active download")
)

// CanonicalTitle is the title-level library identity. Source bookmarks remain
// keyed by their original connector and manga ID.
type CanonicalTitle struct {
	ID               string    `json:"id"`
	NormalizedTitle  string    `json:"normalizedTitle"`
	Title            string    `json:"title"`
	DirectoryName    string    `json:"directoryName"`
	PrimaryConnector string    `json:"primaryConnector"`
	PrimaryMangaID   string    `json:"primaryMangaId"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// CanonicalTitleSource keeps each original bookmark as an alternate source
// under its title-level library entry.
type CanonicalTitleSource struct {
	TitleID            string     `json:"titleId"`
	Title              string     `json:"title"`
	DirectoryName      string     `json:"directoryName"`
	PrimaryConnector   string     `json:"primaryConnector"`
	PrimaryMangaID     string     `json:"primaryMangaId"`
	Connector          string     `json:"connector"`
	ConnectorName      string     `json:"connectorName"`
	MangaID            string     `json:"mangaId"`
	SourceTitle        string     `json:"sourceTitle"`
	LatestChapterTitle string     `json:"latestChapterTitle,omitempty"`
	ChapterCount       int        `json:"chapterCount"`
	DownloadedBytes    int64      `json:"downloadedBytes"`
	DownloadedChapters int        `json:"downloadedChapters"`
	DownloadedPages    int        `json:"downloadedPages"`
	LastSuccessfulScan *time.Time `json:"lastSuccessfulScanAt,omitempty"`
	LastDownloadedAt   *time.Time `json:"lastDownloadedAt,omitempty"`
	ImportedAt         time.Time  `json:"importedAt"`
	IsPrimary          bool       `json:"isPrimary"`
}

// CanonicalChapterCoverage describes a chapter in a canonical title that may
// already cover a selected chapter from one of its sources.
type CanonicalChapterCoverage struct {
	Connector string
	MangaID   string
	TitleKey  string
	Title     string
	Language  string
	State     string
	Path      string
}

type canonicalSourceCandidate struct {
	connector, mangaID, sourceTitle, latestChapter string
	lastSuccess, lastDownloaded, importedAt        int64
	chapterCount                                   int
}

// NormalizeLibraryTitle folds Unicode and case and collapses whitespace.
// It intentionally keeps punctuation so near-matches are never merged.
func NormalizeLibraryTitle(title string) string {
	title = norm.NFC.String(strings.Join(strings.Fields(title), " "))
	title = cases.Fold().String(title)
	return norm.NFC.String(strings.Join(strings.Fields(title), " "))
}

func CanonicalSourceDirectoryName(connector, mangaID string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(connector)) + "\x00" + strings.TrimSpace(mangaID)))
	return hex.EncodeToString(sum[:8])
}

func (s *Store) migrateCanonicalTitleStorage(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS canonical_titles (
  title_id TEXT PRIMARY KEY,
  normalized_title TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  directory_name TEXT NOT NULL UNIQUE,
  primary_connector TEXT NOT NULL DEFAULT '',
  primary_manga_id TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS canonical_title_sources (
  title_id TEXT NOT NULL,
  connector TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  connector_name TEXT NOT NULL DEFAULT '',
  source_title TEXT NOT NULL,
  latest_chapter_title TEXT NOT NULL DEFAULT '',
  chapter_count INTEGER NOT NULL DEFAULT 0,
  last_successful_scan_at INTEGER NOT NULL DEFAULT 0,
  last_downloaded_at INTEGER NOT NULL DEFAULT 0,
  imported_at INTEGER NOT NULL DEFAULT 0,
  manual_link INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (connector, manga_id),
  FOREIGN KEY (title_id) REFERENCES canonical_titles(title_id) ON DELETE CASCADE,
  FOREIGN KEY (connector, manga_id) REFERENCES bookmarks(connector, manga_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_canonical_title_sources_title ON canonical_title_sources(title_id,connector,manga_id);`); err != nil {
		return fmt.Errorf("create canonical title tables: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE canonical_title_sources ADD COLUMN manual_link INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("add canonical source link marker: %w", err)
	}
	// Backfill only missing source mappings. Open is called on every application
	// start; rescanning and rewriting every bookmark would add needless writes to
	// the live reading database on each restart.
	rows, err := s.db.QueryContext(ctx, `SELECT b.connector,b.manga_id FROM bookmarks b
LEFT JOIN canonical_title_sources ts ON ts.connector=b.connector AND ts.manga_id=b.manga_id
WHERE ts.connector IS NULL ORDER BY b.connector,b.manga_id`)
	if err != nil {
		return fmt.Errorf("list bookmarks for canonical title backfill: %w", err)
	}
	type bookmarkKey struct{ connector, mangaID string }
	keys := make([]bookmarkKey, 0)
	for rows.Next() {
		var key bookmarkKey
		if err := rows.Scan(&key.connector, &key.mangaID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read bookmark for canonical title backfill: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate bookmarks for canonical title backfill: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close canonical title backfill query: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, key := range keys {
		_, _, err := syncCanonicalTitleSourceTx(ctx, tx, key.connector, key.mangaID)
		if err != nil {
			return fmt.Errorf("backfill canonical title for %s/%s: %w", key.connector, key.mangaID, err)
		}
	}
	return tx.Commit()
}

func syncCanonicalTitleSourceTx(ctx context.Context, tx *sql.Tx, connector, mangaID string) (newTitleID, oldTitleID string, err error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	if connector == "" || mangaID == "" {
		return "", "", errors.New("connector and manga ID are required for canonical title mapping")
	}
	var title, connectorName string
	var importedAt int64
	var cacheLatest, downloadedLatest sql.NullString
	var lastSuccess, chapterCount, lastDownloaded int64
	err = tx.QueryRowContext(ctx, `SELECT b.title,b.connector_name,b.imported_at,
COALESCE((SELECT c.title FROM chapter_cache c WHERE c.connector=b.connector AND c.manga_id=b.manga_id ORDER BY c.title COLLATE CHAPTERNATURALNOCASE DESC,c.chapter_id DESC LIMIT 1),''),
COALESCE((SELECT MAX(c.checked_at) FROM chapter_cache c WHERE c.connector=b.connector AND c.manga_id=b.manga_id),0),
COALESCE((SELECT count(*) FROM chapter_cache c WHERE c.connector=b.connector AND c.manga_id=b.manga_id),0),
COALESCE((SELECT d.title FROM downloaded_chapters d WHERE d.connector=b.connector AND d.manga_id=b.manga_id ORDER BY d.title COLLATE CHAPTERNATURALNOCASE DESC,d.title_key DESC LIMIT 1),''),
COALESCE((SELECT MAX(d.downloaded_at) FROM downloaded_chapters d WHERE d.connector=b.connector AND d.manga_id=b.manga_id),0)
FROM bookmarks b WHERE b.connector=? AND b.manga_id=?`, connector, mangaID).
		Scan(&title, &connectorName, &importedAt, &cacheLatest, &lastSuccess, &chapterCount, &downloadedLatest, &lastDownloaded)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	title = strings.TrimSpace(title)
	normalized := NormalizeLibraryTitle(title)
	if normalized == "" {
		return "", "", errors.New("bookmark title is empty after normalization")
	}
	var manualLink int
	lookupErr := tx.QueryRowContext(ctx, `SELECT title_id,manual_link FROM canonical_title_sources WHERE connector=? AND manga_id=?`, connector, mangaID).Scan(&oldTitleID, &manualLink)
	if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
		return "", "", lookupErr
	}
	titleID := canonicalTitleID(normalized)
	if manualLink == 1 {
		titleID = oldTitleID
	}
	_, err = ensureCanonicalTitleTx(ctx, tx, titleID, normalized, title)
	if err != nil {
		return "", oldTitleID, err
	}
	latest := cacheLatest.String
	if lastSuccess == 0 || latest == "" {
		if downloadedLatest.Valid && downloadedLatest.String != "" {
			latest = downloadedLatest.String
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO canonical_title_sources(title_id,connector,manga_id,connector_name,source_title,latest_chapter_title,chapter_count,last_successful_scan_at,last_downloaded_at,imported_at,manual_link)
VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id) DO UPDATE SET title_id=excluded.title_id,connector_name=excluded.connector_name,source_title=excluded.source_title,manual_link=MAX(canonical_title_sources.manual_link,excluded.manual_link),
latest_chapter_title=CASE WHEN excluded.last_successful_scan_at>0 OR canonical_title_sources.latest_chapter_title='' THEN excluded.latest_chapter_title ELSE canonical_title_sources.latest_chapter_title END,
chapter_count=CASE WHEN excluded.last_successful_scan_at>0 THEN excluded.chapter_count ELSE canonical_title_sources.chapter_count END,
last_successful_scan_at=MAX(canonical_title_sources.last_successful_scan_at,excluded.last_successful_scan_at),
last_downloaded_at=MAX(canonical_title_sources.last_downloaded_at,excluded.last_downloaded_at),imported_at=excluded.imported_at`,
		titleID, connector, mangaID, connectorName, title, latest, chapterCount, lastSuccess, lastDownloaded, importedAt, manualLink); err != nil {
		return "", oldTitleID, err
	}
	if err := recomputeCanonicalTitlePrimaryTx(ctx, tx, titleID); err != nil {
		return "", oldTitleID, err
	}
	if oldTitleID != "" && oldTitleID != titleID {
		if err := recomputeCanonicalTitlePrimaryTx(ctx, tx, oldTitleID); err != nil {
			return "", oldTitleID, err
		}
	}
	return titleID, oldTitleID, nil
}

// LinkCanonicalTitleSource attaches an alternate bookmark to an existing
// title-level identity without changing its source bookmark, archive paths,
// downloaded chapter records, or reading history. Linking is refused while a
// chapter for the source is actively downloading.
func (s *Store) LinkCanonicalTitleSource(ctx context.Context, sourceConnector, sourceMangaID, targetConnector, targetMangaID string) (CanonicalTitle, error) {
	sourceConnector = strings.ToLower(strings.TrimSpace(sourceConnector))
	sourceMangaID = strings.TrimSpace(sourceMangaID)
	targetConnector = strings.ToLower(strings.TrimSpace(targetConnector))
	targetMangaID = strings.TrimSpace(targetMangaID)
	if sourceConnector == "" || sourceMangaID == "" || targetConnector == "" || targetMangaID == "" {
		return CanonicalTitle{}, errors.New("source and target connector and manga ID are required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CanonicalTitle{}, err
	}
	defer tx.Rollback()
	var targetTitleID, sourceTitleID string
	if err := tx.QueryRowContext(ctx, `SELECT title_id FROM canonical_title_sources WHERE connector=? AND manga_id=?`, targetConnector, targetMangaID).Scan(&targetTitleID); err != nil {
		return CanonicalTitle{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT title_id FROM canonical_title_sources WHERE connector=? AND manga_id=?`, sourceConnector, sourceMangaID).Scan(&sourceTitleID); err != nil {
		return CanonicalTitle{}, err
	}
	if sourceTitleID == targetTitleID {
		if err := tx.Commit(); err != nil {
			return CanonicalTitle{}, err
		}
		return s.CanonicalTitleForSource(ctx, sourceConnector, sourceMangaID)
	}
	var activeCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM chapters WHERE connector=? AND manga_id=? AND state='downloading'`, sourceConnector, sourceMangaID).Scan(&activeCount); err != nil {
		return CanonicalTitle{}, err
	}
	if activeCount > 0 {
		return CanonicalTitle{}, ErrCanonicalTitleSourceActive
	}
	result, err := tx.ExecContext(ctx, `UPDATE canonical_title_sources SET title_id=?,manual_link=1 WHERE connector=? AND manga_id=?`, targetTitleID, sourceConnector, sourceMangaID)
	if err != nil {
		return CanonicalTitle{}, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return CanonicalTitle{}, err
	}
	if updated != 1 {
		return CanonicalTitle{}, sql.ErrNoRows
	}
	if err := recomputeCanonicalTitlePrimaryTx(ctx, tx, targetTitleID); err != nil {
		return CanonicalTitle{}, err
	}
	if err := recomputeCanonicalTitlePrimaryTx(ctx, tx, sourceTitleID); err != nil {
		return CanonicalTitle{}, err
	}
	if err := tx.Commit(); err != nil {
		return CanonicalTitle{}, err
	}
	return s.CanonicalTitleForSource(ctx, sourceConnector, sourceMangaID)
}

func (s *Store) syncCanonicalTitleSource(ctx context.Context, connector, mangaID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, _, err := syncCanonicalTitleSourceTx(ctx, tx, connector, mangaID); err != nil {
		return err
	}
	return tx.Commit()
}

func canonicalTitleID(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func ensureCanonicalTitleTx(ctx context.Context, tx *sql.Tx, titleID, normalized, title string) (string, error) {
	var directoryName string
	err := tx.QueryRowContext(ctx, `SELECT directory_name FROM canonical_titles WHERE title_id=?`, titleID).Scan(&directoryName)
	if err == nil {
		return directoryName, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	base := canonicalTitleDirectory(title)
	for suffix := 0; suffix < 3; suffix++ {
		candidate := base
		if suffix > 0 {
			digest := titleID[:8]
			if suffix == 2 {
				digest = titleID
			}
			candidate = truncateTitleDirectory(base, 160-len(digest)-2) + "--" + digest
		}
		var existingID string
		lookupErr := tx.QueryRowContext(ctx, `SELECT title_id FROM canonical_titles WHERE directory_name=?`, candidate).Scan(&existingID)
		if lookupErr == nil && existingID != titleID {
			continue
		}
		if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			return "", lookupErr
		}
		now := time.Now().UTC().Unix()
		if _, err := tx.ExecContext(ctx, `INSERT INTO canonical_titles(title_id,normalized_title,title,directory_name,updated_at) VALUES(?,?,?,?,?)`, titleID, normalized, title, candidate, now); err != nil {
			return "", err
		}
		return candidate, nil
	}
	return "", fmt.Errorf("could not allocate a unique directory name for canonical title %q", title)
}

func canonicalTitleDirectory(title string) string {
	var result strings.Builder
	for _, r := range strings.TrimSpace(title) {
		if unicode.IsControl(r) {
			continue
		}
		if strings.ContainsRune(`/\\:*?"<>|`, r) {
			result.WriteRune('-')
			continue
		}
		result.WriteRune(r)
	}
	value := strings.TrimRight(strings.TrimSpace(result.String()), ". ")
	if value == "" || value == "." || value == ".." {
		value = "Untitled"
	}
	return truncateTitleDirectory(value, 160)
}

func truncateTitleDirectory(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	end := limit
	for end > 0 && !utf8.ValidString(value[:end]) {
		end--
	}
	return strings.TrimRight(strings.TrimSpace(value[:end]), ". ")
}

func recomputeCanonicalTitlePrimaryTx(ctx context.Context, tx *sql.Tx, titleID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT connector,manga_id,source_title,latest_chapter_title,last_successful_scan_at,last_downloaded_at,imported_at,chapter_count
FROM canonical_title_sources WHERE title_id=?`, titleID)
	if err != nil {
		return err
	}
	candidates := make([]canonicalSourceCandidate, 0, 4)
	for rows.Next() {
		var candidate canonicalSourceCandidate
		if err := rows.Scan(&candidate.connector, &candidate.mangaID, &candidate.sourceTitle, &candidate.latestChapter, &candidate.lastSuccess, &candidate.lastDownloaded, &candidate.importedAt, &candidate.chapterCount); err != nil {
			_ = rows.Close()
			return err
		}
		candidates = append(candidates, candidate)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(candidates) == 0 {
		_, err := tx.ExecContext(ctx, `UPDATE canonical_titles SET primary_connector='',primary_manga_id='',updated_at=? WHERE title_id=?`, time.Now().UTC().Unix(), titleID)
		return err
	}
	best := candidates[0]
	for _, candidate := range candidates[1:] {
		if canonicalSourceOutranks(candidate, best) {
			best = candidate
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE canonical_titles SET title=?,primary_connector=?,primary_manga_id=?,updated_at=? WHERE title_id=?`, best.sourceTitle, best.connector, best.mangaID, time.Now().UTC().Unix(), titleID)
	return err
}

func canonicalSourceOutranks(candidate, current canonicalSourceCandidate) bool {
	candidateWorking := candidate.lastSuccess > 0 || candidate.lastDownloaded > 0
	currentWorking := current.lastSuccess > 0 || current.lastDownloaded > 0
	if candidateWorking != currentWorking {
		return candidateWorking
	}
	if candidate.latestChapter != "" && current.latestChapter != "" {
		if comparison := CompareChapterTitles(candidate.latestChapter, current.latestChapter); comparison != 0 {
			return comparison > 0
		}
	} else if candidate.latestChapter != current.latestChapter {
		return candidate.latestChapter != ""
	}
	if candidate.lastSuccess != current.lastSuccess {
		return candidate.lastSuccess > current.lastSuccess
	}
	if candidate.lastDownloaded != current.lastDownloaded {
		return candidate.lastDownloaded > current.lastDownloaded
	}
	if candidate.chapterCount != current.chapterCount {
		return candidate.chapterCount > current.chapterCount
	}
	if candidate.importedAt != current.importedAt {
		return candidate.importedAt > current.importedAt
	}
	if candidate.connector != current.connector {
		return candidate.connector < current.connector
	}
	return candidate.mangaID < current.mangaID
}

func (s *Store) CanonicalTitleForSource(ctx context.Context, connector, mangaID string) (CanonicalTitle, error) {
	var title CanonicalTitle
	var updated int64
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	err := s.db.QueryRowContext(ctx, `SELECT t.title_id,t.normalized_title,t.title,t.directory_name,t.primary_connector,t.primary_manga_id,t.updated_at
FROM canonical_title_sources ts JOIN canonical_titles t ON t.title_id=ts.title_id WHERE ts.connector=? AND ts.manga_id=?`, connector, mangaID).
		Scan(&title.ID, &title.NormalizedTitle, &title.Title, &title.DirectoryName, &title.PrimaryConnector, &title.PrimaryMangaID, &updated)
	if err != nil {
		return title, err
	}
	title.UpdatedAt = time.Unix(updated, 0).UTC()
	return title, nil
}

func (s *Store) ListCanonicalTitleSources(ctx context.Context) ([]CanonicalTitleSource, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.title_id,t.title,t.directory_name,t.primary_connector,t.primary_manga_id,
ts.connector,ts.connector_name,ts.manga_id,ts.source_title,ts.latest_chapter_title,ts.chapter_count,ts.last_successful_scan_at,ts.last_downloaded_at,ts.imported_at
FROM canonical_titles t JOIN canonical_title_sources ts ON ts.title_id=t.title_id JOIN bookmarks b ON b.connector=ts.connector AND b.manga_id=ts.manga_id
ORDER BY t.title COLLATE NOCASE,ts.connector,ts.manga_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sources := make([]CanonicalTitleSource, 0)
	for rows.Next() {
		var source CanonicalTitleSource
		var lastSuccess, lastDownloaded, importedAt int64
		if err := rows.Scan(&source.TitleID, &source.Title, &source.DirectoryName, &source.PrimaryConnector, &source.PrimaryMangaID,
			&source.Connector, &source.ConnectorName, &source.MangaID, &source.SourceTitle, &source.LatestChapterTitle, &source.ChapterCount,
			&lastSuccess, &lastDownloaded, &importedAt); err != nil {
			return nil, err
		}
		if lastSuccess > 0 {
			value := time.Unix(lastSuccess, 0).UTC()
			source.LastSuccessfulScan = &value
		}
		if lastDownloaded > 0 {
			value := time.Unix(lastDownloaded, 0).UTC()
			source.LastDownloadedAt = &value
		}
		if importedAt > 0 {
			source.ImportedAt = time.Unix(importedAt, 0).UTC()
		}
		source.IsPrimary = source.Connector == source.PrimaryConnector && source.MangaID == source.PrimaryMangaID
		sources = append(sources, source)
	}
	return sources, rows.Err()
}

// ListCanonicalChapterCoverage returns downloaded and active chapters for a
// canonical title. Failed chapters are intentionally excluded so a working
// alternate connector can be queued.
func (s *Store) ListCanonicalChapterCoverage(ctx context.Context, connector, mangaID string) ([]CanonicalChapterCoverage, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	if connector == "" || mangaID == "" {
		return nil, errors.New("connector and manga ID are required for canonical chapter coverage")
	}
	rows, err := s.db.QueryContext(ctx, `
WITH current_title AS (
  SELECT title_id FROM canonical_title_sources WHERE connector=? AND manga_id=?
), coverage AS (
  SELECT d.connector,d.manga_id,d.title_key,d.title,
         CASE WHEN d.title_key LIKE '% lang en' THEN 'en'
              WHEN d.title_key LIKE '% lang id' THEN 'id'
              WHEN lower(d.title) LIKE '%(en)%' OR lower(d.title) LIKE '%(english)%' THEN 'en'
              WHEN lower(d.title) LIKE '%(id)%' OR lower(d.title) LIKE '%(indonesian)%' THEN 'id'
              ELSE '' END AS language,
         'downloaded' AS state,d.download_path
  FROM current_title current
  JOIN canonical_title_sources ts ON ts.title_id=current.title_id
  JOIN downloaded_chapters d ON d.connector=ts.connector AND d.manga_id=ts.manga_id
  UNION ALL
  SELECT c.connector,c.manga_id,'' AS title_key,c.title,c.language,c.state,c.download_path
  FROM current_title current
  JOIN canonical_title_sources ts ON ts.title_id=current.title_id
  JOIN chapters c ON c.connector=ts.connector AND c.manga_id=ts.manga_id
  WHERE c.state IN ('queued','downloading')
)
SELECT connector,manga_id,title_key,title,language,state,download_path FROM coverage
	ORDER BY connector,manga_id,title COLLATE CHAPTERNATURALNOCASE`, connector, mangaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	coverage := make([]CanonicalChapterCoverage, 0)
	for rows.Next() {
		var item CanonicalChapterCoverage
		if err := rows.Scan(&item.Connector, &item.MangaID, &item.TitleKey, &item.Title, &item.Language, &item.State, &item.Path); err != nil {
			return nil, err
		}
		coverage = append(coverage, item)
	}
	return coverage, rows.Err()
}
