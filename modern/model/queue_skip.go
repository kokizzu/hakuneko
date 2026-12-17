package model

import (
	"context"
	"errors"
	"strings"
	"time"
)

// SkipQueuedChapters removes selected pending or failed chapters from automatic
// download scans. Cached available chapters without a queue row are inserted as
// skipped records so later scans keep them skipped. A manual queue request can
// re-enable a skipped chapter later.
func (s *Store) SkipQueuedChapters(ctx context.Context, connector, mangaID string, chapterIDs []string, reason string) (int, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	reason = strings.TrimSpace(reason)
	if connector == "" || mangaID == "" {
		return 0, errors.New("connector and manga ID are required to skip queued chapters")
	}
	if reason == "" {
		return 0, errors.New("a reason is required to skip queued chapters")
	}
	unique := make(map[string]struct{}, len(chapterIDs))
	for _, chapterID := range chapterIDs {
		if chapterID = strings.TrimSpace(chapterID); chapterID != "" {
			unique[chapterID] = struct{}{}
		}
	}
	if len(unique) == 0 {
		return 0, errors.New("at least one chapter ID is required to skip queued chapters")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	skipped := 0
	for chapterID := range unique {
		now := time.Now().UTC().Unix()
		result, err := tx.ExecContext(ctx, `UPDATE chapters SET state='skipped',error=?,updated_at=? WHERE connector=? AND manga_id=? AND chapter_id=? AND state IN ('queued','error','available')`, reason, now, connector, mangaID, chapterID)
		if err != nil {
			return skipped, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return skipped, err
		}
		skipped += int(rows)
		if rows > 0 {
			continue
		}
		cachedRows, err := tx.QueryContext(ctx, `SELECT title,language FROM chapter_cache WHERE connector=? AND manga_id=? AND chapter_id=?`, connector, mangaID, chapterID)
		if err != nil {
			return skipped, err
		}
		var cached []CachedChapter
		for cachedRows.Next() {
			var chapter CachedChapter
			if err := cachedRows.Scan(&chapter.Title, &chapter.Language); err != nil {
				_ = cachedRows.Close()
				return skipped, err
			}
			chapter.ID = chapterID
			cached = append(cached, chapter)
		}
		if err := cachedRows.Err(); err != nil {
			_ = cachedRows.Close()
			return skipped, err
		}
		if err := cachedRows.Close(); err != nil {
			return skipped, err
		}
		for _, chapter := range cached {
			result, err := tx.ExecContext(ctx, `INSERT INTO chapters(connector,manga_id,chapter_id,title,language,state,download_path,error,updated_at)
VALUES(?,?,?,?,?,'skipped','',?,?) ON CONFLICT(connector,manga_id,chapter_id,language) DO UPDATE SET title=excluded.title,state='skipped',download_path='',error=excluded.error,updated_at=excluded.updated_at
WHERE chapters.state IN ('queued','error','available','skipped')`, connector, mangaID, chapter.ID, chapter.Title, chapter.Language, reason, now)
			if err != nil {
				return skipped, err
			}
			rows, err := result.RowsAffected()
			if err != nil {
				return skipped, err
			}
			skipped += int(rows)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return skipped, nil
}
