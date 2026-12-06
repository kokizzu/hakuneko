package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type DeletedTitle struct {
	Connector          string    `json:"connector"`
	MangaID            string    `json:"mangaId"`
	Title              string    `json:"title"`
	Reason             string    `json:"reason,omitempty"`
	DeletedAt          time.Time `json:"deletedAt"`
	WasRead            bool      `json:"wasRead"`
	LastReadChapter    string    `json:"lastReadChapter,omitempty"`
	LastReadAt         time.Time `json:"lastReadAt,omitempty"`
	DownloadedChapters int       `json:"downloadedChapters"`
}

type DeletedTitleError struct {
	Deleted DeletedTitle
}

func (e *DeletedTitleError) Error() string {
	return e.Deleted.WarningAt(time.Now().UTC())
}

func (d DeletedTitle) WarningAt(now time.Time) string {
	ageDays := int(now.UTC().Sub(d.DeletedAt.UTC()).Hours() / 24)
	if ageDays < 0 {
		ageDays = 0
	}
	var warning string
	if d.WasRead {
		warning = fmt.Sprintf("This title was already read and you chose to delete it on %s (%d days ago); re-download is blocked.", d.DeletedAt.Format("2006-01-02"), ageDays)
	} else {
		warning = fmt.Sprintf("You chose to delete this title on %s (%d days ago); re-download is blocked.", d.DeletedAt.Format("2006-01-02"), ageDays)
	}
	if d.Reason != "" {
		warning += " Reason: " + d.Reason
	}
	return warning
}

func (s *Store) GetDeletedTitle(ctx context.Context, connector, mangaID string) (DeletedTitle, bool, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	if connector == "" || mangaID == "" {
		return DeletedTitle{}, false, errors.New("connector and manga ID are required to check a deletion record")
	}
	var deleted DeletedTitle
	var deletedAt int64
	var wasRead int
	var lastReadAt sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT connector,manga_id,title,reason,deleted_at,was_read,last_read_chapter,last_read_at,downloaded_chapters
FROM deleted_titles WHERE connector=? AND manga_id=?`, connector, mangaID).
		Scan(&deleted.Connector, &deleted.MangaID, &deleted.Title, &deleted.Reason, &deletedAt, &wasRead, &deleted.LastReadChapter, &lastReadAt, &deleted.DownloadedChapters)
	if errors.Is(err, sql.ErrNoRows) {
		return DeletedTitle{}, false, nil
	}
	if err != nil {
		return DeletedTitle{}, false, err
	}
	deleted.DeletedAt = time.Unix(deletedAt, 0).UTC()
	deleted.WasRead = wasRead != 0
	if lastReadAt.Valid {
		deleted.LastReadAt = time.Unix(lastReadAt.Int64, 0).UTC()
	}
	return deleted, true, nil
}

// RemoveBookmark records the user's deletion decision independently of the
// bookmark row, then lets foreign-key cascades clear queued and cached state.
// The returned paths are the exact locally tracked chapter files for cleanup.
func (s *Store) RemoveBookmark(ctx context.Context, connector, mangaID string) (DeletedTitle, []string, error) {
	return s.RemoveBookmarkWithReason(ctx, connector, mangaID, "")
}

func (s *Store) RemoveBookmarkWithReason(ctx context.Context, connector, mangaID, reason string) (DeletedTitle, []string, error) {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	reason = strings.TrimSpace(reason)
	if connector == "" || mangaID == "" {
		return DeletedTitle{}, nil, errors.New("connector and manga ID are required to remove a bookmark")
	}
	if len(reason) > 1000 {
		return DeletedTitle{}, nil, errors.New("deletion reason must be 1000 characters or fewer")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DeletedTitle{}, nil, err
	}
	defer tx.Rollback()

	deleted := DeletedTitle{Connector: connector, MangaID: mangaID, DeletedAt: time.Now().UTC()}
	var lastReadAt sql.NullInt64
	var lastReadChapter sql.NullString
	var lastReadStatus sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT b.title,p.chapter_title,p.status,p.updated_at
FROM bookmarks b LEFT JOIN reading_progress p ON p.connector=b.connector AND p.manga_id=b.manga_id
WHERE b.connector=? AND b.manga_id=?`, connector, mangaID).
		Scan(&deleted.Title, &lastReadChapter, &lastReadStatus, &lastReadAt)
	if err != nil {
		return DeletedTitle{}, nil, err
	}
	if lastReadChapter.Valid {
		deleted.LastReadChapter = lastReadChapter.String
	}
	deleted.WasRead = deleted.LastReadChapter != "" && lastReadStatus.String == ReadingStatusRead
	if lastReadAt.Valid {
		deleted.LastReadAt = time.Unix(lastReadAt.Int64, 0).UTC()
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM downloaded_chapters WHERE connector=? AND manga_id=?`, connector, mangaID).Scan(&deleted.DownloadedChapters); err != nil {
		return DeletedTitle{}, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND download_path<>'' ORDER BY title_key`, connector, mangaID)
	if err != nil {
		return DeletedTitle{}, nil, err
	}
	paths := make([]string, 0)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			_ = rows.Close()
			return DeletedTitle{}, nil, err
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return DeletedTitle{}, nil, err
	}
	if err := rows.Close(); err != nil {
		return DeletedTitle{}, nil, err
	}
	var lastReadValue any
	if lastReadAt.Valid {
		lastReadValue = lastReadAt.Int64
	}
	deleted.Reason = reason
	if _, err := tx.ExecContext(ctx, `INSERT INTO deleted_titles(connector,manga_id,title,reason,deleted_at,was_read,last_read_chapter,last_read_at,downloaded_chapters)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id) DO UPDATE SET title=excluded.title,reason=excluded.reason,deleted_at=excluded.deleted_at,was_read=excluded.was_read,last_read_chapter=excluded.last_read_chapter,last_read_at=excluded.last_read_at,downloaded_chapters=excluded.downloaded_chapters`,
		deleted.Connector, deleted.MangaID, deleted.Title, deleted.Reason, deleted.DeletedAt.Unix(), deleted.WasRead, deleted.LastReadChapter, lastReadValue, deleted.DownloadedChapters); err != nil {
		return DeletedTitle{}, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM bookmarks WHERE connector=? AND manga_id=?`, connector, mangaID); err != nil {
		return DeletedTitle{}, nil, err
	}
	if err := tx.Commit(); err != nil {
		return DeletedTitle{}, nil, err
	}
	return deleted, paths, nil
}
