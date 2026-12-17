package presentation

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaChapterRouteFallsBackToSQLiteSourceCache(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	archivePath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	pageNames := []string{"001.jpg", "002.webp", "003.png", "notes.txt"}
	if err := writeTestCBZ(archivePath, pageNames); err != nil {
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
	downloadedKey := domain.ChapterTitleKey("Chapter 1", "en")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: downloadedKey, Title: "Chapter 1", Path: archivePath,
	}); err != nil {
		t.Fatal(err)
	}
	pageCount, err := domain.CountCBZPages(archivePath)
	if err != nil || pageCount != 3 {
		t.Fatalf("CountCBZPages() = %d, %v; want 3 image pages", pageCount, err)
	}
	if err := store.UpdateDownloadedChapterPageCount(ctx, "fixture", "alpha", downloadedKey, pageCount); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []model.CachedChapter{
		{ID: "chapter-1", Title: "Chapter 1", Language: "en"},
		{ID: "chapter-2", Title: "Chapter 2", Language: "id"},
	}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, downloadDir, false, ".cbz")
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), filepath.Join(root, "library.sqlite"), downloadDir).App()

	response, err := app.Test(httptest.NewRequest("GET", "/api/manga/chapters?connector=fixture&mangaId=alpha", nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("chapter list status = %d", response.StatusCode)
	}
	defer response.Body.Close()
	var result struct {
		SourceError     string `json:"sourceError"`
		CacheUsed       bool   `json:"cacheUsed"`
		Total           int    `json:"total"`
		DownloadedCount int    `json:"downloadedCount"`
		AvailableCount  int    `json:"availableCount"`
		DownloadedPages int    `json:"downloadedPageCount"`
		PageCountsReady bool   `json:"pageCountsReady"`
		Chapters        []struct {
			ID           string `json:"id"`
			Title        string `json:"title"`
			Downloaded   bool   `json:"downloaded"`
			Downloadable bool   `json:"downloadable"`
			PageCount    int    `json:"pageCount"`
		} `json:"chapters"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.SourceError == "" || !result.CacheUsed {
		t.Fatalf("upstream failure/cache flags = %q/%v; want error and cached fallback", result.SourceError, result.CacheUsed)
	}
	if result.Total != 2 || result.DownloadedCount != 1 || result.AvailableCount != 1 || len(result.Chapters) != 2 {
		t.Fatalf("chapter totals = %d total, %d downloaded, %d available, rows=%+v", result.Total, result.DownloadedCount, result.AvailableCount, result.Chapters)
	}
	if result.Chapters[0].ID != "chapter-1" || !result.Chapters[0].Downloaded {
		t.Fatalf("cached downloaded chapter = %+v", result.Chapters[0])
	}
	if !result.PageCountsReady || result.DownloadedPages != 3 || result.Chapters[0].PageCount != 3 {
		t.Fatalf("downloaded page totals = ready %v, total %d, chapter %+v; want 3 pages", result.PageCountsReady, result.DownloadedPages, result.Chapters[0])
	}
	if result.Chapters[1].ID != "chapter-2" || result.Chapters[1].Downloaded || result.Chapters[1].Downloadable {
		t.Fatalf("cached available chapter = %+v", result.Chapters[1])
	}
}

func TestMangaChapterRouteCanReturnCachedChaptersWithoutWaitingForSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Manga Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []model.CachedChapter{{ID: "chapter-1", Title: "Chapter 1", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), filepath.Join(root, "library.sqlite"), filepath.Join(root, "downloads")).App()

	response, err := app.Test(httptest.NewRequest("GET", "/api/manga/chapters?connector=fixture&mangaId=alpha&cached=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("cached chapter list status = %d", response.StatusCode)
	}
	defer response.Body.Close()
	var result struct {
		SourceError string `json:"sourceError"`
		CacheUsed   bool   `json:"cacheUsed"`
		Refreshing  bool   `json:"refreshing"`
		Chapters    []struct {
			ID           string `json:"id"`
			Downloadable bool   `json:"downloadable"`
		} `json:"chapters"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.SourceError != "" || !result.CacheUsed || !result.Refreshing {
		t.Fatalf("cached response flags = source error %q, cache %v, refreshing %v; want cached data without a source error while refresh is pending", result.SourceError, result.CacheUsed, result.Refreshing)
	}
	if len(result.Chapters) != 1 || result.Chapters[0].ID != "chapter-1" || result.Chapters[0].Downloadable {
		t.Fatalf("cached chapters = %+v; want the stored row, temporarily not downloadable", result.Chapters)
	}
}

func writeTestCBZ(path string, names []string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(file)
	for _, name := range names {
		entry, err := archive.Create(name)
		if err != nil {
			_ = archive.Close()
			_ = file.Close()
			return err
		}
		if _, err := entry.Write([]byte("fixture")); err != nil {
			_ = archive.Close()
			_ = file.Close()
			return err
		}
	}
	if err := archive.Close(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
