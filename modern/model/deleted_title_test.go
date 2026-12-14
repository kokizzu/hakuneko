package model

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRemoveBookmarkPersistsReadDeletionAndBlocksReimport(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	bookmark := Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if added, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one bookmark", added, err)
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "ch-7", "chapter-7", "Chapter 7"); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteReadingProgress(ctx, "fixture", "alpha", "ch-7", "chapter-7", "Chapter 7"); err != nil {
		t.Fatal(err)
	}
	chapterPath := filepath.Join(t.TempDir(), "Chapter 7.cbz")
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-7", Title: "Chapter 7", Path: chapterPath,
	}); err != nil {
		t.Fatal(err)
	}

	reason := "Finished reading and clearing the local copy"
	deleted, paths, err := store.RemoveBookmarkWithReason(ctx, "fixture", "alpha", reason)
	if err != nil {
		t.Fatal(err)
	}
	if deleted.Title != "Manga Alpha" || !deleted.WasRead || deleted.LastReadChapter != "Chapter 7" || deleted.Reason != reason {
		t.Fatalf("deleted title = %+v; expected title and last-read context", deleted)
	}
	if deleted.DeletedAt.IsZero() || time.Since(deleted.DeletedAt) > time.Minute {
		t.Fatalf("deleted_at = %v; expected a recent timestamp", deleted.DeletedAt)
	}
	if deleted.DownloadedChapters != 1 || len(paths) != 1 || paths[0] != chapterPath {
		t.Fatalf("deleted files = %d, %v; expected one chapter at %q", deleted.DownloadedChapters, paths, chapterPath)
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetBookmark() error = %v; want sql.ErrNoRows", err)
	}

	blocked, found, err := store.GetDeletedTitle(ctx, "fixture", "alpha")
	if err != nil || !found {
		t.Fatalf("GetDeletedTitle() = %+v, %v, %v; want persisted record", blocked, found, err)
	}
	if !blocked.WasRead || blocked.Title != "Manga Alpha" || blocked.Reason != reason || !strings.Contains(blocked.WarningAt(time.Now().UTC()), reason) || !strings.Contains(blocked.WarningAt(time.Now().UTC()), "already read") {
		t.Fatalf("deletion warning does not include read state: %q", blocked.WarningAt(time.Now().UTC()))
	}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err == nil {
		t.Fatal("AddBookmarks() succeeded for a title with a deletion record")
	} else {
		var deletedErr *DeletedTitleError
		if !errors.As(err, &deletedErr) || !strings.Contains(err.Error(), deleted.DeletedAt.Format("2006-01-02")) || !strings.Contains(err.Error(), "days ago") {
			t.Fatalf("reimport error = %v; want dated deletion warning", err)
		}
	}

	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Manga Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatalf("ImportLegacy() after deletion: %v", err)
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("legacy import recreated deleted bookmark: %v", err)
	}
}

func TestRemoveBookmarkDoesNotCallStartedChapterRead(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "fixture", MangaID: "started", Title: "Started Manga"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "started", "ch-1", "chapter-1", "Chapter 1"); err != nil {
		t.Fatal(err)
	}
	deleted, _, err := store.RemoveBookmark(ctx, "fixture", "started")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.WasRead || !strings.Contains(deleted.WarningAt(time.Now().UTC()), "chose to delete this title") || strings.Contains(deleted.WarningAt(time.Now().UTC()), "already read") {
		t.Fatalf("started chapter deletion state = %+v; warning = %q", deleted, deleted.WarningAt(time.Now().UTC()))
	}
}

func TestRemoveBookmarkKeepsManuallyReadChapterHistory(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "fixture", MangaID: "manual-read", Title: "Manual Read Manga"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChapterReadState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "chapter 1 lang en", "Chapter 1", true); err != nil {
		t.Fatal(err)
	}
	deleted, _, err := store.RemoveBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if !deleted.WasRead || deleted.LastReadChapter != "" {
		t.Fatalf("deleted manual-read title = %+v; expected a read warning without changing last-read progress", deleted)
	}
	readChapters, err := store.ListChapterReadTitleKeys(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !readChapters["chapter 1 lang en"] {
		t.Fatalf("deleted chapter read history = %v, error %v; want Chapter 1 retained", readChapters, err)
	}
}
