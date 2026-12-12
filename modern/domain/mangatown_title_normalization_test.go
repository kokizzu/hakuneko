package domain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaTownChapterTitlesIgnoreBookTitleCase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<div class="chapter_list"><a href="/manga/rain_curtain/c001/">Rain Curtain 1</a></div>`))
	}))
	defer server.Close()

	connector := siteConnector{id: "mangatown", base: server.URL, kind: "mangatown", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangatown", MangaID: "/manga/rain_curtain/", Title: "rain curtain"}
	chapters, err := connector.ListChapters(context.Background(), http.DefaultClient, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "1" {
		t.Fatalf("MangaTown chapters = %+v, want chapter title 1 after removing the case-insensitive manga prefix", chapters)
	}
}

func TestMangaTownRekeysAndReimportsPrefixedArchiveNames(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	downloadDir := t.TempDir()
	archivePath := filepath.Join(downloadDir, "Mangatown", "Rain Curtain", "Rain Curtain 1.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	bookmark := model.Bookmark{
		Connector: "mangatown", ConnectorName: "Mangatown",
		MangaID: "https://www.mangatown.com/manga/rain_curtain/", Title: "Rain Curtain",
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	oldKey := ChapterTitleKey("Rain Curtain 1", "en")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: oldKey,
		Title: "Rain Curtain 1", Path: archivePath, PageCount: 37,
	}); err != nil {
		t.Fatal(err)
	}

	library := NewLibrary(store, "")
	if err := library.RekeyDownloadedChapters(ctx); err != nil {
		t.Fatal(err)
	}
	wantKey := ChapterTitleKey("1", "en")
	chapter, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, wantKey)
	if err != nil {
		t.Fatalf("get rekeyed chapter: %v", err)
	}
	if chapter.Title != "1" || chapter.Path != archivePath || chapter.PageCount != 37 {
		t.Fatalf("rekeyed chapter = %+v, want title 1, original path, and 37 pages", chapter)
	}

	if _, err := library.ImportExistingDownloads(ctx, downloadDir, true, ".cbz"); err != nil {
		t.Fatal(err)
	}
	chapters, err := store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].TitleKey != wantKey || chapters[0].Title != "1" {
		t.Fatalf("imported chapters after restart = %+v, want one canonical chapter keyed as 1 lang en", chapters)
	}
}
