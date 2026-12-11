package model

import (
	"context"
	"errors"
	"strings"
	"time"
)

// SkipQueuedChapters removes selected pending or failed chapters from automatic
// download scans while keeping a reason in the chapter record. A manual queue
// request can re-enable a skipped chapter later.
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
		result, err := tx.ExecContext(ctx, `UPDATE chapters SET state='skipped',error=?,updated_at=? WHERE connector=? AND manga_id=? AND chapter_id=? AND state IN ('queued','error')`, reason, time.Now().UTC().Unix(), connector, mangaID, chapterID)
		if err != nil {
			return skipped, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return skipped, err
		}
		skipped += int(rows)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return skipped, nil
}
