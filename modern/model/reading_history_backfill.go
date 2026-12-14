package model

import (
	"context"
	"errors"
	"strings"
)

// BackfillReadingProgressIfUnchanged advances a title's last-read marker only
// when the progress row still matches the snapshot used to prepare the
// backfill. A nil expected value means the title had no progress row when the
// plan was made. Read status is accepted only when Go already has an explicit
// chapter_read_states record for that chapter; legacy markers alone cannot
// prove completion.
func (s *Store) BackfillReadingProgressIfUnchanged(ctx context.Context, next ReadingProgress, expected *ReadingProgress) (bool, error) {
	next.Connector = strings.ToLower(strings.TrimSpace(next.Connector))
	next.MangaID = strings.TrimSpace(next.MangaID)
	next.ChapterID = strings.TrimSpace(next.ChapterID)
	next.TitleKey = strings.TrimSpace(next.TitleKey)
	next.ChapterTitle = strings.TrimSpace(next.ChapterTitle)
	if next.Connector == "" || next.MangaID == "" || (next.ChapterID == "" && next.TitleKey == "") || next.TitleKey == "" || next.ChapterTitle == "" {
		return false, errors.New("connector, manga ID, chapter title, and title key are required")
	}
	if next.Status != ReadingStatusStarted && next.Status != ReadingStatusRead {
		return false, errors.New("backfilled reading status must be started or read")
	}
	if next.Page < 1 {
		next.Page = 1
	}
	if expected != nil && (expected.Connector != next.Connector || expected.MangaID != next.MangaID) {
		return false, errors.New("expected progress belongs to a different title")
	}
	expectedUpdatedAt := int64(0)
	if expected != nil && !expected.UpdatedAt.IsZero() {
		expectedUpdatedAt = expected.UpdatedAt.Unix()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if next.Status == ReadingStatusRead {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM chapter_read_states WHERE connector=? AND manga_id=? AND title_key=?`, next.Connector, next.MangaID, next.TitleKey).Scan(&exists); err != nil {
			return false, errors.New("cannot backfill finished status without an existing Go chapter-read record")
		}
	}

	// Legacy chaptermarks have no per-title timestamp. Keep the timestamp
	// unknown instead of making old reading activity appear to have happened
	// during this migration.
	updatedAt := int64(0)
	var result interface{ RowsAffected() (int64, error) }
	if expected == nil {
		result, err = tx.ExecContext(ctx, `INSERT INTO reading_progress(connector,manga_id,chapter_id,title_key,chapter_title,status,page_number,updated_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id) DO NOTHING`, next.Connector, next.MangaID, next.ChapterID, next.TitleKey, next.ChapterTitle, next.Status, next.Page, updatedAt)
	} else {
		result, err = tx.ExecContext(ctx, `UPDATE reading_progress SET chapter_id=?,title_key=?,chapter_title=?,status=?,page_number=?,updated_at=?
WHERE connector=? AND manga_id=? AND chapter_id=? AND title_key=? AND chapter_title=? AND status=? AND page_number=? AND updated_at=?`,
			next.ChapterID, next.TitleKey, next.ChapterTitle, next.Status, next.Page, updatedAt,
			expected.Connector, expected.MangaID, expected.ChapterID, expected.TitleKey, expected.ChapterTitle, expected.Status, expected.Page, expectedUpdatedAt)
	}
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if changed == 0 {
		return false, nil
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
