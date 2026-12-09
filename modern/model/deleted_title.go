package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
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
	LastReadStatus     string    `json:"lastReadStatus,omitempty"`
	LastReadPage       int       `json:"lastReadPage,omitempty"`
	LastReadAt         time.Time `json:"lastReadAt,omitempty"`
	DownloadedChapters int       `json:"downloadedChapters"`
	PreservedFiles     []string  `json:"preservedFiles,omitempty"`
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
	var preservedFilesJSON string
	err := s.db.QueryRowContext(ctx, `SELECT connector,manga_id,title,reason,deleted_at,was_read,last_read_chapter,last_read_status,last_read_page,last_read_at,downloaded_chapters,preserved_files_json
FROM deleted_titles WHERE connector=? AND manga_id=?`, connector, mangaID).
		Scan(&deleted.Connector, &deleted.MangaID, &deleted.Title, &deleted.Reason, &deletedAt, &wasRead, &deleted.LastReadChapter, &deleted.LastReadStatus, &deleted.LastReadPage, &lastReadAt, &deleted.DownloadedChapters, &preservedFilesJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return DeletedTitle{}, false, nil
	}
	if err != nil {
		return DeletedTitle{}, false, err
	}
	deleted.DeletedAt = time.Unix(deletedAt, 0).UTC()
	deleted.WasRead = wasRead != 0
	if err := json.Unmarshal([]byte(preservedFilesJSON), &deleted.PreservedFiles); err != nil {
		return DeletedTitle{}, false, fmt.Errorf("decode preserved file list: %w", err)
	}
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
	return s.removeBookmarkWithReason(ctx, connector, mangaID, reason, false, nil)
}

// DetachBookmarkWithReason removes a bookmark and its indexed state while
// retaining the exact reviewed chapter files on disk and in the deletion ledger.
func (s *Store) DetachBookmarkWithReason(ctx context.Context, connector, mangaID, reason string, expectedFiles []string) (DeletedTitle, []string, error) {
	return s.removeBookmarkWithReason(ctx, connector, mangaID, reason, true, expectedFiles)
}

func (s *Store) removeBookmarkWithReason(ctx context.Context, connector, mangaID, reason string, preserveFiles bool, expectedFiles []string) (DeletedTitle, []string, error) {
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
	var lastReadPage sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT b.title,p.chapter_title,p.status,p.page_number,p.updated_at
FROM bookmarks b LEFT JOIN reading_progress p ON p.connector=b.connector AND p.manga_id=b.manga_id
WHERE b.connector=? AND b.manga_id=?`, connector, mangaID).
		Scan(&deleted.Title, &lastReadChapter, &lastReadStatus, &lastReadPage, &lastReadAt)
	if err != nil {
		return DeletedTitle{}, nil, err
	}
	if lastReadChapter.Valid {
		deleted.LastReadChapter = lastReadChapter.String
	}
	deleted.LastReadStatus = lastReadStatus.String
	deleted.WasRead = deleted.LastReadChapter != "" && deleted.LastReadStatus == ReadingStatusRead
	if lastReadPage.Valid {
		deleted.LastReadPage = int(lastReadPage.Int64)
	}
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
	if preserveFiles {
		currentFiles, err := canonicalStoredPaths(paths)
		if err != nil {
			return DeletedTitle{}, nil, err
		}
		expected, err := canonicalStoredPaths(expectedFiles)
		if err != nil {
			return DeletedTitle{}, nil, err
		}
		if !sameStoredPaths(currentFiles, expected) {
			return DeletedTitle{}, nil, errors.New("download files changed after the detach preview; review a fresh preview before detaching")
		}
		deleted.PreservedFiles = expected
	}
	var lastReadValue any
	if lastReadAt.Valid {
		lastReadValue = lastReadAt.Int64
	}
	preservedFilesJSON, err := json.Marshal(deleted.PreservedFiles)
	if err != nil {
		return DeletedTitle{}, nil, fmt.Errorf("encode preserved file list: %w", err)
	}
	deleted.Reason = reason
	if _, err := tx.ExecContext(ctx, `INSERT INTO deleted_titles(connector,manga_id,title,reason,deleted_at,was_read,last_read_chapter,last_read_status,last_read_page,last_read_at,downloaded_chapters,preserved_files_json)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id) DO UPDATE SET title=excluded.title,reason=excluded.reason,deleted_at=excluded.deleted_at,was_read=excluded.was_read,last_read_chapter=excluded.last_read_chapter,last_read_status=excluded.last_read_status,last_read_page=excluded.last_read_page,last_read_at=excluded.last_read_at,downloaded_chapters=excluded.downloaded_chapters,preserved_files_json=excluded.preserved_files_json`,
		deleted.Connector, deleted.MangaID, deleted.Title, deleted.Reason, deleted.DeletedAt.Unix(), deleted.WasRead, deleted.LastReadChapter, deleted.LastReadStatus, deleted.LastReadPage, lastReadValue, deleted.DownloadedChapters, string(preservedFilesJSON)); err != nil {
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

func canonicalStoredPaths(paths []string) ([]string, error) {
	canonical := make([]string, 0, len(paths))
	for _, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve chapter path: %w", err)
		}
		canonical = append(canonical, filepath.Clean(absolute))
	}
	sort.Strings(canonical)
	return canonical, nil
}

func sameStoredPaths(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
