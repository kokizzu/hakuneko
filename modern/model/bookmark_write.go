package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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
		bookmark.Tags = normalizeBookmarkTags(bookmark.Tags)
		deleted, found, err := s.GetDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID)
		if err != nil {
			return 0, fmt.Errorf("check deletion record for %s: %w", bookmark.Title, err)
		}
		if found {
			return 0, &DeletedTitleError{Deleted: deleted}
		}
		normalized[index] = bookmark
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO bookmarks(connector,manga_id,connector_name,title,tags_json,imported_at) VALUES(?,?,?,?,?,?)`)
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
		tagsJSON, err := json.Marshal(bookmark.Tags)
		if err != nil {
			return 0, err
		}
		result, err := stmt.ExecContext(ctx, bookmark.Connector, bookmark.MangaID, bookmark.ConnectorName, bookmark.Title, string(tagsJSON), importedAt.Unix())
		if err != nil {
			return 0, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		added += int(rows)
		if _, _, err := syncCanonicalTitleSourceTx(ctx, tx, bookmark.Connector, bookmark.MangaID); err != nil {
			return 0, fmt.Errorf("index canonical title for %s: %w", bookmark.Title, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}

func (s *Store) UpdateBookmarkMetadata(ctx context.Context, connector, mangaID, title string, tags []string) error {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	title = strings.TrimSpace(title)
	if connector == "" || mangaID == "" {
		return errors.New("connector and manga ID are required to update title metadata")
	}
	if len(tags) == 0 {
		if title == "" {
			return nil
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE bookmarks SET title=? WHERE connector=? AND manga_id=?`, title, connector, mangaID); err != nil {
			return err
		}
		return s.syncCanonicalTitleSource(ctx, connector, mangaID)
	}
	tagsJSON, err := json.Marshal(normalizeBookmarkTags(tags))
	if err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE bookmarks SET title=?,tags_json=? WHERE connector=? AND manga_id=?`, title, string(tagsJSON), connector, mangaID); err != nil {
		return err
	}
	return s.syncCanonicalTitleSource(ctx, connector, mangaID)
}

// UpdateBookmarkTitleIfExpected corrects one source bookmark title only when
// its current title still matches the caller's reviewed value. It updates the
// canonical title index in the same transaction and leaves tags, chapter
// downloads, queue state, and reading history untouched.
func (s *Store) UpdateBookmarkTitleIfExpected(ctx context.Context, connector, mangaID, expectedTitle, title string) error {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	expectedTitle = strings.TrimSpace(expectedTitle)
	title = strings.TrimSpace(title)
	if connector == "" || mangaID == "" || expectedTitle == "" || title == "" {
		return errors.New("connector, manga ID, expected title, and new title are required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE bookmarks SET title=? WHERE connector=? AND manga_id=? AND title=?`, title, connector, mangaID, expectedTitle)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated == 0 {
		var currentTitle string
		if err := tx.QueryRowContext(ctx, `SELECT title FROM bookmarks WHERE connector=? AND manga_id=?`, connector, mangaID).Scan(&currentTitle); err != nil {
			return err
		}
		return fmt.Errorf("bookmark title changed: expected %q, found %q", expectedTitle, currentTitle)
	}
	if _, _, err := syncCanonicalTitleSourceTx(ctx, tx, connector, mangaID); err != nil {
		return fmt.Errorf("update canonical title index: %w", err)
	}
	return tx.Commit()
}

// UpdateBookmarkTags replaces only the source tags and leaves bookmark title,
// reading progress, queue state, and deletion history untouched.
func (s *Store) UpdateBookmarkTags(ctx context.Context, connector, mangaID string, tags []string) error {
	connector = strings.ToLower(strings.TrimSpace(connector))
	mangaID = strings.TrimSpace(mangaID)
	if connector == "" || mangaID == "" {
		return errors.New("connector and manga ID are required to update bookmark tags")
	}
	tagsJSON, err := json.Marshal(normalizeBookmarkTags(tags))
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE bookmarks SET tags_json=? WHERE connector=? AND manga_id=?`, string(tagsJSON), connector, mangaID)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func normalizeBookmarkTags(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	result := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.Join(strings.Fields(strings.TrimSpace(tag)), " ")
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, tag)
	}
	sort.SliceStable(result, func(i, j int) bool { return strings.ToLower(result[i]) < strings.ToLower(result[j]) })
	return result
}
