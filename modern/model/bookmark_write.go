package model

import (
	"context"
	"errors"
	"strings"
	"time"
)

func (s *Store) AddBookmarks(ctx context.Context, bookmarks []Bookmark) (int, error) {
	if len(bookmarks) == 0 {
		return 0, nil
	}
	normalized := make([]Bookmark, len(bookmarks))
	for index, bookmark := range bookmarks {
		if strings.TrimSpace(bookmark.Connector) == "" || strings.TrimSpace(bookmark.MangaID) == "" || strings.TrimSpace(bookmark.Title) == "" {
			return 0, errors.New("bookmark connector, manga ID, and title are required")
		}
		bookmark.Connector = strings.ToLower(strings.TrimSpace(bookmark.Connector))
		bookmark.MangaID = strings.TrimSpace(bookmark.MangaID)
		bookmark.ConnectorName = strings.TrimSpace(bookmark.ConnectorName)
		bookmark.Title = strings.TrimSpace(bookmark.Title)
		normalized[index] = bookmark
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO bookmarks(connector,manga_id,connector_name,title,imported_at) VALUES(?,?,?,?,?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	added := 0
	now := time.Now().UTC()
	for _, bookmark := range normalized {
		importedAt := bookmark.ImportedAt.UTC()
		if importedAt.IsZero() {
			importedAt = now
		}
		result, err := stmt.ExecContext(ctx, bookmark.Connector, bookmark.MangaID, bookmark.ConnectorName, bookmark.Title, importedAt.Unix())
		if err != nil {
			return 0, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		added += int(rows)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}
