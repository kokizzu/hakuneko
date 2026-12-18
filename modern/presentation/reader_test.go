package presentation

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaAndReaderRoutesListAndServeDownloadedCBZPages(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	archivePath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p4sAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(archive)
	metadata, err := writer.Create("ComicInfo.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.Write([]byte("non-image archive entry")); err != nil {
		t.Fatal(err)
	}
	page, err := writer.Create("0001.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := page.Write(png); err != nil {
		t.Fatal(err)
	}
	pageWithoutExtension, err := writer.Create("0002")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pageWithoutExtension.Write(png); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Manga Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateBookmarkTags(ctx, "fixture", "alpha", []string{"Manhwa", "Drama"}); err != nil {
		t.Fatal(err)
	}
	titleKey := domain.ChapterTitleKey("Chapter 1", "en")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: titleKey, Title: "Chapter 1", Path: archivePath,
	}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, downloadDir, false, ".cbz")
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), filepath.Join(root, "library.sqlite"), downloadDir).App()

	chaptersRequest := httptest.NewRequest("GET", "/api/manga/chapters?connector=fixture&mangaId=alpha", nil)
	chaptersResponse, err := app.Test(chaptersRequest)
	if err != nil {
		t.Fatal(err)
	}
	if chaptersResponse.StatusCode != 200 {
		t.Fatalf("chapters status = %d", chaptersResponse.StatusCode)
	}
	var listing struct {
		SourceError string `json:"sourceError"`
		Chapters    []struct {
			Title      string `json:"title"`
			TitleKey   string `json:"titleKey"`
			Downloaded bool   `json:"downloaded"`
		} `json:"chapters"`
	}
	if err := json.NewDecoder(chaptersResponse.Body).Decode(&listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Chapters) != 1 || listing.Chapters[0].Title != "Chapter 1" || listing.Chapters[0].TitleKey != titleKey || !listing.Chapters[0].Downloaded {
		t.Fatalf("chapter list = %+v", listing)
	}
	if listing.SourceError == "" {
		t.Fatal("unsupported connector should explain that only local chapters are shown")
	}

	queryValues := url.Values{"connector": {"fixture"}, "mangaId": {"alpha"}, "titleKey": {titleKey}}
	query := queryValues.Encode()
	pagesResponse, err := app.Test(httptest.NewRequest("GET", "/api/reader/pages?"+query, nil))
	if err != nil {
		t.Fatal(err)
	}
	if pagesResponse.StatusCode != 200 {
		t.Fatalf("reader page list status = %d", pagesResponse.StatusCode)
	}
	var pages struct {
		MangaTitle string   `json:"mangaTitle"`
		Title      string   `json:"title"`
		Tags       []string `json:"tags"`
		Pages      []struct {
			Index     int    `json:"index"`
			PageIndex int    `json:"pageIndex"`
			Name      string `json:"name"`
		} `json:"pages"`
	}
	if err := json.NewDecoder(pagesResponse.Body).Decode(&pages); err != nil {
		t.Fatal(err)
	}
	if pages.MangaTitle != "Manga Alpha" || pages.Title != "Chapter 1" || len(pages.Tags) != 2 || pages.Tags[0] != "Drama" || pages.Tags[1] != "Manhwa" || len(pages.Pages) != 2 || pages.Pages[0].Index != 1 || pages.Pages[0].PageIndex != 0 || pages.Pages[0].Name != "0001.png" || pages.Pages[1].Index != 2 || pages.Pages[1].PageIndex != 1 || pages.Pages[1].Name != "0002" {
		t.Fatalf("reader pages = %+v", pages)
	}

	pageResponse, err := app.Test(httptest.NewRequest("GET", "/api/reader/page?"+query+"&index=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	if pageResponse.StatusCode != 200 || pageResponse.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("reader page response = status %d content-type %q", pageResponse.StatusCode, pageResponse.Header.Get("Content-Type"))
	}
	body, err := io.ReadAll(pageResponse.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, png) {
		t.Fatal("reader page response did not match the CBZ image bytes")
	}

	pageWithoutExtensionResponse, err := app.Test(httptest.NewRequest("GET", "/api/reader/page?"+query+"&index=2", nil))
	if err != nil {
		t.Fatal(err)
	}
	if pageWithoutExtensionResponse.StatusCode != 200 || pageWithoutExtensionResponse.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("extensionless reader page response = status %d content-type %q", pageWithoutExtensionResponse.StatusCode, pageWithoutExtensionResponse.Header.Get("Content-Type"))
	}
}

func TestReaderRejectsDownloadedArchiveOutsideConfiguredDirectory(t *testing.T) {
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloadDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.cbz")
	if err := os.WriteFile(outside, []byte("not an archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Manga Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	titleKey := domain.ChapterTitleKey("Chapter 1", "en")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: titleKey, Title: "Chapter 1", Path: outside}); err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, downloadDir, false, ".cbz"), t.TempDir(), "library.sqlite", downloadDir).App()
	query := url.Values{"connector": {"fixture"}, "mangaId": {"alpha"}, "titleKey": {titleKey}}
	request := httptest.NewRequest("GET", "/api/reader/pages?"+query.Encode(), nil)
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 403 {
		t.Fatalf("outside archive status = %d, want 403", response.StatusCode)
	}
}

func TestNHentaiReaderResolvesOneshotAliasToDownloadedChapter(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	archivePath := filepath.Join(downloadDir, "nHentai", "Oneshot.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(archiveFile)
	metadata, err := archive.Create("gallery-info.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.Write([]byte("gallery metadata")); err != nil {
		t.Fatal(err)
	}
	page, err := archive.Create("001.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := page.Write([]byte("page")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const mangaID = "https://nhentai.net/g/100602/"
	legacy := []byte(`[{"title":{"connector":"nHentai","manga":"Sample gallery"},"key":{"connector":"nhentai","manga":"https://nhentai.net/g/100602/"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "nhentai", MangaID: mangaID, TitleKey: "oneshot lang en", Title: "Oneshot", Path: archivePath,
	}); err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, downloadDir, false, ".cbz"), t.TempDir(), filepath.Join(root, "library.sqlite"), downloadDir).App()
	query := url.Values{"connector": {"nhentai"}, "mangaId": {mangaID}, "titleKey": {"oneshot"}}
	queryString := query.Encode()

	pagesResponse, err := app.Test(httptest.NewRequest("GET", "/api/reader/pages?"+queryString, nil))
	if err != nil {
		t.Fatal(err)
	}
	if pagesResponse.StatusCode != 200 {
		t.Fatalf("nHentai reader pages status = %d, want 200", pagesResponse.StatusCode)
	}
	var result struct {
		MangaTitle string `json:"mangaTitle"`
		Title      string `json:"title"`
		TitleKey   string `json:"titleKey"`
		Pages      []struct {
			Index     int `json:"index"`
			PageIndex int `json:"pageIndex"`
		} `json:"pages"`
	}
	if err := json.NewDecoder(pagesResponse.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.MangaTitle != "Sample gallery" || result.Title != "Oneshot" || result.TitleKey != "oneshot lang en" || len(result.Pages) != 1 || result.Pages[0].Index != 1 || result.Pages[0].PageIndex != 0 {
		t.Fatalf("nHentai reader result = %+v", result)
	}

	pageResponse, err := app.Test(httptest.NewRequest("GET", "/api/reader/page?"+queryString+"&index=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	if pageResponse.StatusCode != 200 {
		t.Fatalf("nHentai reader image status = %d, want 200", pageResponse.StatusCode)
	}
}

func TestReaderMissingArchiveInvalidatesDownloadUsageAndPreservesProgress(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	archivePath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	const titleKey = "chapter 1 lang en"
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey,
		Title: "Chapter 1", Path: archivePath, PageCount: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", titleKey, "Chapter 1", 2); err != nil {
		t.Fatal(err)
	}
	server := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, downloadDir, false, ".cbz"), t.TempDir(), databasePath, downloadDir)
	server.refreshDownloadUsage()
	before := server.diskUsage.byTitle[downloadUsageKey(bookmark.Connector, bookmark.MangaID)]
	if before.Chapters != 1 || before.Pages != 2 {
		t.Fatalf("cached downloaded usage before archive disappears = %+v; want one chapter and two pages", before)
	}
	if err := os.Remove(archivePath); err != nil {
		t.Fatal(err)
	}
	query := url.Values{"connector": {bookmark.Connector}, "mangaId": {bookmark.MangaID}, "titleKey": {titleKey}}
	response, err := server.App().Test(httptest.NewRequest("GET", "/api/reader/pages?"+query.Encode(), nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 404 {
		t.Fatalf("reader status = %d; want 404 for a missing archive", response.StatusCode)
	}
	if !server.diskUsage.loadedAt.IsZero() {
		t.Fatalf("download usage cache remains valid at %s after stale archive cleanup", server.diskUsage.loadedAt)
	}
	progress, found, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if !found || progress.TitleKey != titleKey || progress.Page != 2 || progress.Status != model.ReadingStatusStarted {
		t.Fatalf("reading progress after stale archive cleanup = %+v, found=%t; want the started marker on page 2", progress, found)
	}
	server.refreshDownloadUsage()
	if usage := server.diskUsage.byTitle[downloadUsageKey(bookmark.Connector, bookmark.MangaID)]; usage.Chapters != 0 || usage.Pages != 0 {
		t.Fatalf("download usage after stale archive cleanup = %+v; want zero chapters and pages", usage)
	}
}
