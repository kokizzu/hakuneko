package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type CachedManga struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

func (s *Store) migrateSourceCatalog(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS source_catalog_items (
  connector TEXT NOT NULL,
  query_key TEXT NOT NULL,
  manga_id TEXT NOT NULL,
  title TEXT NOT NULL,
  url TEXT NOT NULL,
  synced_at INTEGER NOT NULL,
  PRIMARY KEY (connector, query_key, manga_id)
);
CREATE INDEX IF NOT EXISTS idx_source_catalog_title ON source_catalog_items(connector,query_key,title COLLATE NOCASE);
CREATE TABLE IF NOT EXISTS source_catalog_syncs (
  connector TEXT NOT NULL,
  query_key TEXT NOT NULL,
  query_text TEXT NOT NULL,
  synced_at INTEGER NOT NULL,
  result_count INTEGER NOT NULL,
  PRIMARY KEY (connector, query_key)
);`)
	if err != nil {
		return fmt.Errorf("migrate source catalog cache: %w", err)
	}
	return nil
}

func (s *Store) ReplaceSourceCatalog(ctx context.Context, connector, query string, items []CachedManga) error {
	connector = strings.ToLower(strings.TrimSpace(connector))
	query = strings.TrimSpace(strings.Join(strings.Fields(query), " "))
	if connector == "" || query == "" {
		return errors.New("connector and search query are required")
	}
	queryKey := strings.ToLower(query)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM source_catalog_items WHERE connector=? AND query_key=?`, connector, queryKey); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO source_catalog_items(connector,query_key,manga_id,title,url,synced_at) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	now := time.Now().UTC()
	seen := make(map[string]struct{}, len(items))
	resultCount := 0
	for _, item := range items {
		item.ID = strings.TrimSpace(item.ID)
		item.Title = strings.TrimSpace(item.Title)
		item.URL = strings.TrimSpace(item.URL)
		if item.ID == "" || item.Title == "" || item.URL == "" {
			return errors.New("catalog items require an ID, title, and URL")
		}
		if _, duplicate := seen[item.ID]; duplicate {
			continue
		}
		seen[item.ID] = struct{}{}
		if _, err := stmt.ExecContext(ctx, connector, queryKey, item.ID, item.Title, item.URL, now.Unix()); err != nil {
			return err
		}
		resultCount++
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO source_catalog_syncs(connector,query_key,query_text,synced_at,result_count) VALUES(?,?,?,?,?)
ON CONFLICT(connector,query_key) DO UPDATE SET query_text=excluded.query_text,synced_at=excluded.synced_at,result_count=excluded.result_count`,
		connector, queryKey, query, now.Unix(), resultCount); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListSourceCatalog(ctx context.Context, connector, query string, limit, offset int) ([]CachedManga, int, time.Time, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	queryKey := strings.ToLower(strings.TrimSpace(strings.Join(strings.Fields(query), " ")))
	if connector == "" || queryKey == "" {
		return nil, 0, time.Time{}, errors.New("connector and search query are required")
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM source_catalog_items WHERE connector=? AND query_key=?`, connector, queryKey).Scan(&total); err != nil {
		return nil, 0, time.Time{}, err
	}
	var syncedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT synced_at FROM source_catalog_syncs WHERE connector=? AND query_key=?`, connector, queryKey).Scan(&syncedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, 0, time.Time{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT manga_id,title,url FROM source_catalog_items WHERE connector=? AND query_key=? ORDER BY title COLLATE NOCASE,manga_id LIMIT ? OFFSET ?`, connector, queryKey, limit, offset)
	if err != nil {
		return nil, 0, time.Time{}, err
	}
	defer rows.Close()
	items := make([]CachedManga, 0, min(total, limit))
	for rows.Next() {
		var item CachedManga
		if err := rows.Scan(&item.ID, &item.Title, &item.URL); err != nil {
			return nil, 0, time.Time{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, time.Time{}, err
	}
	var lastSync time.Time
	if syncedAt > 0 {
		lastSync = time.Unix(syncedAt, 0).UTC()
	}
	return items, total, lastSync, nil
}
