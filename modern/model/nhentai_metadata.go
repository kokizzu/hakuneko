package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const nhentaiConnectorID = "nhentai"

type NHentaiOneShotMetadataState struct {
	DownloadedRows        int  `json:"downloadedRows"`
	StaleDownloadedRows   int  `json:"staleDownloadedRows"`
	DistinctDownloadPaths int  `json:"distinctDownloadPaths"`
	QueueRows             int  `json:"queueRows"`
	StaleQueueRows        int  `json:"staleQueueRows"`
	ReadingProgressStale  bool `json:"readingProgressStale"`
}

func (state NHentaiOneShotMetadataState) NeedsNormalization() bool {
	return state.StaleDownloadedRows > 0 || state.StaleQueueRows > 0 || state.ReadingProgressStale
}

// AuditNHentaiOneShotMetadata reports local rows that do not use the canonical
// one-shot chapter returned by the nHentai connector.
func (s *Store) AuditNHentaiOneShotMetadata(ctx context.Context, mangaID, chapterID, titleKey string) (NHentaiOneShotMetadataState, error) {
	state := NHentaiOneShotMetadataState{}
	rows, err := s.db.QueryContext(ctx, `SELECT title_key,title,download_path FROM downloaded_chapters WHERE connector=? AND manga_id=?`, nhentaiConnectorID, mangaID)
	if err != nil {
		return state, err
	}
	paths := make(map[string]struct{})
	for rows.Next() {
		var oldKey, title, path string
		if err := rows.Scan(&oldKey, &title, &path); err != nil {
			_ = rows.Close()
			return state, err
		}
		state.DownloadedRows++
		if oldKey != titleKey || title != "Oneshot" {
			state.StaleDownloadedRows++
		}
		if path != "" {
			paths[path] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return state, err
	}
	if err := rows.Close(); err != nil {
		return state, err
	}
	state.DistinctDownloadPaths = len(paths)

	if err := s.db.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(CASE WHEN title<>'Oneshot' THEN 1 ELSE 0 END),0) FROM chapters WHERE connector=? AND manga_id=?`, nhentaiConnectorID, mangaID).Scan(&state.QueueRows, &state.StaleQueueRows); err != nil {
		return state, err
	}
	var oldChapterID, oldTitleKey, oldTitle string
	err = s.db.QueryRowContext(ctx, `SELECT chapter_id,title_key,chapter_title FROM reading_progress WHERE connector=? AND manga_id=?`, nhentaiConnectorID, mangaID).Scan(&oldChapterID, &oldTitleKey, &oldTitle)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}
	if err == nil {
		state.ReadingProgressStale = oldChapterID != chapterID || oldTitleKey != titleKey || oldTitle != "Oneshot"
	}
	return state, nil
}

// NormalizeNHentaiOneShotMetadata updates only database metadata. It refuses to
// collapse records that point at different files, preserving those rows for review.
func (s *Store) NormalizeNHentaiOneShotMetadata(ctx context.Context, mangaID, chapterID, titleKey string) error {
	mangaID = strings.TrimSpace(mangaID)
	chapterID = strings.TrimSpace(chapterID)
	titleKey = strings.TrimSpace(titleKey)
	if mangaID == "" || chapterID == "" || titleKey == "" {
		return errors.New("nHentai manga ID, one-shot chapter ID, and title key are required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT download_path,discovered_at,downloaded_at,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? ORDER BY discovered_at DESC`, nhentaiConnectorID, mangaID)
	if err != nil {
		return err
	}
	paths := make(map[string]struct{})
	var path string
	var discoveredAt int64
	var downloadedAt int64
	var pageCount int
	for rows.Next() {
		var currentPath string
		var currentDiscoveredAt int64
		var currentDownloadedAt int64
		var currentPageCount int
		if err := rows.Scan(&currentPath, &currentDiscoveredAt, &currentDownloadedAt, &currentPageCount); err != nil {
			_ = rows.Close()
			return err
		}
		if currentPath != "" {
			paths[currentPath] = struct{}{}
			if path == "" {
				path = currentPath
			}
		}
		if currentDiscoveredAt > discoveredAt {
			discoveredAt = currentDiscoveredAt
		}
		if currentDownloadedAt > downloadedAt {
			downloadedAt = currentDownloadedAt
		}
		if currentPageCount > pageCount {
			pageCount = currentPageCount
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(paths) > 1 {
		return fmt.Errorf("nHentai one-shot metadata has %d distinct downloaded paths; preserving rows for review", len(paths))
	}
	if path != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=?`, nhentaiConnectorID, mangaID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,page_count,discovered_at,downloaded_at) VALUES(?,?,?,?,?,?,?,?)`, nhentaiConnectorID, mangaID, titleKey, "Oneshot", path, pageCount, discoveredAt, downloadedAt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chapters SET title='Oneshot' WHERE connector=? AND manga_id=? AND title<>'Oneshot'`, nhentaiConnectorID, mangaID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reading_progress SET chapter_id=?,title_key=?,chapter_title='Oneshot' WHERE connector=? AND manga_id=?`, chapterID, titleKey, nhentaiConnectorID, mangaID); err != nil {
		return err
	}
	return tx.Commit()
}
