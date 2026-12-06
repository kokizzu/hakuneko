package model

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNormalizeNHentaiOneShotMetadataPreservesDownloadedFileAndLastRead(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/527316/", Title: "Example gallery title"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	legacyTitleKey := "example gallery title"
	canonicalTitleKey := "oneshot lang en"
	path := filepath.Join(t.TempDir(), "gallery.cbz")
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	wantDownloadedAt := time.Unix(fileInfo.ModTime().Unix(), 0).UTC()
	if err := store.RecordDownloadedChapter(ctx, ExistingChapter{
		Connector: "nhentai", MangaID: bookmark.MangaID, TitleKey: legacyTitleKey,
		Title: bookmark.Title, Path: path,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, "nhentai", bookmark.MangaID, "527316", legacyTitleKey, bookmark.Title); err != nil {
		t.Fatal(err)
	}
	state, err := store.AuditNHentaiOneShotMetadata(ctx, bookmark.MangaID, "527316", canonicalTitleKey)
	if err != nil {
		t.Fatal(err)
	}
	if !state.NeedsNormalization() || state.StaleDownloadedRows != 1 || !state.ReadingProgressStale || state.DistinctDownloadPaths != 1 {
		t.Fatalf("audit state = %+v; want one stale download and last-read row", state)
	}
	if err := store.NormalizeNHentaiOneShotMetadata(ctx, bookmark.MangaID, "527316", canonicalTitleKey); err != nil {
		t.Fatal(err)
	}
	chapters, err := store.ListDownloadedChapters(ctx, "nhentai", bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "Oneshot" || chapters[0].TitleKey != canonicalTitleKey || chapters[0].Path != path {
		t.Fatalf("downloaded metadata = %+v; want preserved file under canonical Oneshot", chapters)
	}
	bookmarks, _, err := store.ListBookmarks(ctx, "", "nhentai", 10, 0)
	if err != nil || len(bookmarks) != 1 || bookmarks[0].LastDownloadedAt == nil || !bookmarks[0].LastDownloadedAt.Equal(wantDownloadedAt) {
		t.Fatalf("nHentai last downloaded timestamp = %+v, err %v; want %s", bookmarks, err, wantDownloadedAt.Format(time.RFC3339))
	}
	progress, found, err := store.GetReadingProgress(ctx, "nhentai", bookmark.MangaID)
	if err != nil || !found || progress.ChapterID != "527316" || progress.TitleKey != canonicalTitleKey || progress.ChapterTitle != "Oneshot" {
		t.Fatalf("reading progress = %+v, found %v, err %v; want canonical Oneshot", progress, found, err)
	}
}

func TestNormalizeNHentaiOneShotMetadataRefusesDifferentFiles(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/527316/", Title: "Example gallery title"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(t.TempDir(), "a.cbz"), filepath.Join(t.TempDir(), "b.cbz")}
	for index, titleKey := range []string{"legacy-a", "legacy-b"} {
		if err := os.WriteFile(paths[index], []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordDownloadedChapter(ctx, ExistingChapter{Connector: "nhentai", MangaID: bookmark.MangaID, TitleKey: titleKey, Title: "Old title", Path: paths[index]}); err != nil {
			t.Fatal(err)
		}
	}
	err = store.NormalizeNHentaiOneShotMetadata(ctx, bookmark.MangaID, "527316", "oneshot lang en")
	if err == nil {
		t.Fatal("NormalizeNHentaiOneShotMetadata() succeeded with multiple paths; want review error")
	}
	chapters, err := store.ListDownloadedChapters(ctx, "nhentai", bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 {
		t.Fatalf("download rows after refused normalization = %d; want both preserved", len(chapters))
	}
}
