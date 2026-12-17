package model

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestForgetDownloadedChapterMappingRefusesChapterStateReferences(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "fixture", MangaID: "series-1", Title: "Series One"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "_variants")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: "variants lang en", Title: "_variants", Path: path}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-variants", "_variants", "en", "downloaded", path, ""); err != nil {
		t.Fatal(err)
	}
	removed, err := store.ForgetDownloadedChapterMapping(ctx, bookmark.Connector, bookmark.MangaID, "variants lang en", path)
	if err == nil || removed {
		t.Fatalf("ForgetDownloadedChapterMapping() = %v, %v; want safe refusal", removed, err)
	}
	if _, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, "variants lang en"); err != nil {
		t.Fatalf("download mapping was removed despite chapter-state reference: %v", err)
	}
}

func TestDeleteDownloadedChapterFilesSkipsOnlySelectedRows(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "zazamanga", MangaID: "loner-life", Title: "Loner Life"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"Chapter 56.1": filepath.Join(t.TempDir(), "Chapter 56.1.cbz"),
		"Chapter 57.1": filepath.Join(t.TempDir(), "Chapter 57.1.cbz"),
		"Chapter 10":   filepath.Join(t.TempDir(), "Chapter 10.cbz"),
	}
	for title, path := range paths {
		if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
			t.Fatal(err)
		}
		chapterID := "chapter-" + title
		if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapterID, title, "en", "downloaded", path, ""); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordDownloadedChapter(ctx, ExistingChapter{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: title + " lang en", Title: title, Path: path,
		}); err != nil {
			t.Fatal(err)
		}
	}

	const reason = "Only Chapters 56.1 and 57.1 were requested"
	deleted, err := store.DeleteDownloadedChapterFiles(ctx, bookmark.Connector, bookmark.MangaID, []string{paths["Chapter 10"]}, reason, []DownloadedChapterSkip{{
		ID: "chapter-Chapter 10", Title: "Chapter 10", Language: "en", TitleKey: "Chapter 10 lang en",
	}})
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteDownloadedChapterFiles() = %d, %v; want one deleted chapter", deleted, err)
	}
	remaining, err := store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 {
		t.Fatalf("remaining downloaded chapters = %d; want 2", len(remaining))
	}
	for _, title := range []string{"Chapter 56.1", "Chapter 57.1"} {
		if _, err := os.Stat(paths[title]); err != nil {
			t.Fatalf("kept %s archive: %v", title, err)
		}
		state, path, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-"+title, "en")
		if err != nil || !found || state != "downloaded" || path != paths[title] {
			t.Fatalf("kept %s state = %q, %q, found=%v, err=%v", title, state, path, found, err)
		}
	}
	state, path, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-Chapter 10", "en")
	if err != nil || !found || state != "skipped" || path != "" {
		t.Fatalf("removed chapter state = %q, %q, found=%v, err=%v; want skipped without stale path", state, path, found, err)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || states["chapter-Chapter 10"].State != "skipped" || states["chapter-Chapter 10"].Error != reason {
		t.Fatalf("removed chapter queue state = %+v, err=%v", states["chapter-Chapter 10"], err)
	}
}

func TestDeleteDownloadedChapterFilesRejectsSharedPath(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []Bookmark{
		{Connector: "fixture", MangaID: "alpha", Title: "Alpha"},
		{Connector: "fixture", MangaID: "beta", Title: "Beta"},
	}
	if _, err := store.AddBookmarks(ctx, bookmarks); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "shared.cbz")
	if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bookmark := range bookmarks {
		if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "Chapter 1", "en", "downloaded", path, ""); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordDownloadedChapter(ctx, ExistingChapter{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: path,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.DeleteDownloadedChapterFiles(ctx, "fixture", "alpha", []string{path}, "remove duplicate", []DownloadedChapterSkip{{
		ID: "chapter-1", Title: "Chapter 1", Language: "en", TitleKey: "chapter 1 lang en",
	}}); err == nil {
		t.Fatal("DeleteDownloadedChapterFiles() accepted a path shared with another bookmark")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("shared archive was changed: %v", err)
	}
}
