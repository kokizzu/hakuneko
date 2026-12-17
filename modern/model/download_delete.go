package model

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// DownloadedChapterSkip identifies a cached source chapter covered by a
// selected archive so deletion can persist a skip even when no queue row exists.
type DownloadedChapterSkip struct {
	ID       string
	Title    string
	Language string
	TitleKey string
}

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
func (s *Store) DeleteDownloadedChapterFiles(ctx context.Context, connector, mangaID string, paths []string, reason string, skippedChapters []DownloadedChapterSkip) (int, error) {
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
	if len(skippedChapters) == 0 {
		return 0, errors.New("selected files must match cached source chapters so automatic scans can keep them skipped")
	}
	skipsByTitleKey := make(map[string][]DownloadedChapterSkip, len(skippedChapters))
	for _, chapter := range skippedChapters {
		chapter.ID = strings.TrimSpace(chapter.ID)
		chapter.Title = strings.TrimSpace(chapter.Title)
		chapter.Language = strings.TrimSpace(chapter.Language)
		chapter.TitleKey = strings.TrimSpace(chapter.TitleKey)
		if chapter.ID == "" || chapter.Title == "" || chapter.Language == "" || chapter.TitleKey == "" {
			return 0, errors.New("cached source chapter ID, title, language, and title key are required to persist a skip")
		}
		duplicate := false
		for _, existing := range skipsByTitleKey[chapter.TitleKey] {
			if existing.ID == chapter.ID && existing.Language == chapter.Language {
				duplicate = true
				break
			}
		}
		if !duplicate {
			skipsByTitleKey[chapter.TitleKey] = append(skipsByTitleKey[chapter.TitleKey], chapter)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Unix()
	deleted := 0
	selectedTitleKeys := make(map[string]struct{})
	for path := range unique {
		fileRows, err := tx.QueryContext(ctx, `SELECT title_key FROM downloaded_chapters WHERE connector=? AND manga_id=? AND download_path=?`, connector, mangaID, path)
		if err != nil {
			return 0, err
		}
		titleKeys := make([]string, 0, 1)
		for fileRows.Next() {
			var titleKey string
			if err := fileRows.Scan(&titleKey); err != nil {
				_ = fileRows.Close()
				return 0, err
			}
			titleKeys = append(titleKeys, titleKey)
		}
		if err := fileRows.Err(); err != nil {
			_ = fileRows.Close()
			return 0, err
		}
		if err := fileRows.Close(); err != nil {
			return 0, err
		}
		if len(titleKeys) == 0 {
			return 0, errors.New("selected chapter file is no longer tracked by this bookmark")
		}
		for _, titleKey := range titleKeys {
			if len(skipsByTitleKey[titleKey]) == 0 {
				return 0, errors.New("selected chapter file has no matching cached source chapter to skip")
			}
			selectedTitleKeys[titleKey] = struct{}{}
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
		affected, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		deleted += int(affected)
		if _, err := tx.ExecContext(ctx, `UPDATE chapters SET state='skipped',download_path='',error=?,updated_at=?
WHERE connector=? AND manga_id=? AND download_path=?`, reason, now, connector, mangaID, path); err != nil {
			return 0, err
		}
	}
	for titleKey := range skipsByTitleKey {
		if _, selected := selectedTitleKeys[titleKey]; !selected {
			return 0, errors.New("skip metadata does not match any selected chapter file")
		}
		for _, chapter := range skipsByTitleKey[titleKey] {
			var state string
			err := tx.QueryRowContext(ctx, `SELECT state FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, connector, mangaID, chapter.ID, chapter.Language).Scan(&state)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return 0, err
			}
			if state == "downloading" {
				return 0, errors.New("selected chapter has an active download")
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO chapters(connector,manga_id,chapter_id,title,language,state,download_path,error,updated_at)
VALUES(?,?,?,?,?,'skipped','',?,?) ON CONFLICT(connector,manga_id,chapter_id,language) DO UPDATE SET title=excluded.title,state='skipped',download_path='',error=excluded.error,updated_at=excluded.updated_at
WHERE chapters.state<>'downloading'`, connector, mangaID, chapter.ID, chapter.Title, chapter.Language, reason, now); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}
