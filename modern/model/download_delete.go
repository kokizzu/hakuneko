package model

import (
	"context"
	"errors"
	"strings"
)

// ClearDownloadedChapters forgets the local archives while keeping the title,
// its bookmark, and its reading progress. The next scan can queue missing files.
func (s *Store) ClearDownloadedChapters(ctx context.Context, connector, mangaID string) (int, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	if connector == "" || mangaID == "" {
		return 0, errors.New("connector and manga ID are required to clear downloaded chapters")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM downloaded_chapters WHERE connector=? AND manga_id=?`, connector, mangaID).Scan(&count); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=?`, connector, mangaID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chapters SET state='available',download_path='',error='',updated_at=strftime('%s','now')
WHERE connector=? AND manga_id=? AND state='downloaded'`, connector, mangaID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}
