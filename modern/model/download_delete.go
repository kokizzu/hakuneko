package model

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ForgetDownloadedChapterMapping removes one exact archive index row without
// deleting the referenced path or changing reading history. It refuses to
// remove the row while a chapter-state record still references that path.
func (s *Store) ForgetDownloadedChapterMapping(ctx context.Context, connector, mangaID, titleKey, path string) (bool, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	titleKey = strings.TrimSpace(titleKey)
	path = strings.TrimSpace(path)
	if connector == "" || mangaID == "" || titleKey == "" || path == "" {
		return false, errors.New("connector, manga ID, title key, and exact path are required to forget a downloaded chapter mapping")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var chapterReferences int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM chapters WHERE connector=? AND manga_id=? AND download_path=?`, connector, mangaID, path).Scan(&chapterReferences); err != nil {
		return false, err
	}
	if chapterReferences > 0 {
		return false, errors.New("downloaded chapter mapping is still referenced by chapter state")
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=? AND download_path=?`, connector, mangaID, titleKey, path)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if rows == 0 {
		return false, nil
	}
	if rows != 1 {
		return false, errors.New("exact downloaded chapter mapping delete affected multiple rows")
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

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

// DeleteDownloadedChapterFiles removes exact selected local archive records
// and marks their source rows skipped so automatic scans do not restore them.
func (s *Store) DeleteDownloadedChapterFiles(ctx context.Context, connector, mangaID string, paths []string, reason string) (int, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	reason = strings.TrimSpace(reason)
	if connector == "" || mangaID == "" {
		return 0, errors.New("connector and manga ID are required to delete selected downloaded chapters")
	}
	if reason == "" {
		return 0, errors.New("a reason is required to keep deleted chapters out of automatic scans")
	}
	unique := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			return 0, errors.New("selected chapter file path is empty")
		}
		unique[path] = struct{}{}
	}
	if len(unique) == 0 {
		return 0, errors.New("at least one downloaded chapter file is required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Unix()
	deleted := 0
	for path := range unique {
		var owned int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM downloaded_chapters WHERE connector=? AND manga_id=? AND download_path=?`, connector, mangaID, path).Scan(&owned); err != nil {
			return 0, err
		}
		if owned == 0 {
			return 0, errors.New("selected chapter file is no longer tracked by this bookmark")
		}
		var shared int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM downloaded_chapters WHERE download_path=? AND (connector<>? OR manga_id<>?)`, path, connector, mangaID).Scan(&shared); err != nil {
			return 0, err
		}
		if shared > 0 {
			return 0, errors.New("selected chapter file is shared with another bookmark")
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=? AND download_path=?`, connector, mangaID, path)
		if err != nil {
			return 0, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		deleted += int(rows)
		if _, err := tx.ExecContext(ctx, `UPDATE chapters SET state='skipped',download_path='',error=?,updated_at=?
WHERE connector=? AND manga_id=? AND download_path=?`, reason, now, connector, mangaID, path); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}
