package presentation

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
			Connector     string `json:"connector"`
			ConnectorName string `json:"connectorName"`
			MangaID       string `json:"mangaId"`
			ID            string `json:"id"`
			Title         string `json:"title"`
			Downloaded    bool   `json:"downloaded"`
			Downloadable  bool   `json:"downloadable"`
			PageCount     int    `json:"pageCount"`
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
	if result.Chapters[0].Connector != "fixture" || result.Chapters[0].ConnectorName != "Fixture" || result.Chapters[0].MangaID != "alpha" || result.Chapters[1].Connector != "fixture" || result.Chapters[1].ConnectorName != "Fixture" || result.Chapters[1].MangaID != "alpha" {
		t.Fatalf("chapter connector attribution = %+v, %+v; want the exact source on every row", result.Chapters[0], result.Chapters[1])
	}
	if !result.PageCountsReady || result.DownloadedPages != 3 || result.Chapters[0].PageCount != 3 {
		t.Fatalf("downloaded page totals = ready %v, total %d, chapter %+v; want 3 pages", result.PageCountsReady, result.DownloadedPages, result.Chapters[0])
	}
	if result.Chapters[1].ID != "chapter-2" || result.Chapters[1].Downloaded || result.Chapters[1].Downloadable {
		t.Fatalf("cached available chapter = %+v", result.Chapters[1])
	}
}

func TestMangaChapterRouteNormalizesCachedAsuraAgeLabelBeforeMatchingDownload(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{
		Connector:     "asurascans",
		ConnectorName: "Asura Scans",
		MangaID:       "https://asurascans.com/comics/invincible-mumu-a2cee785",
		Title:         "Invincible Mumu",
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, "Chapter 10.cbz")
	if err := os.WriteFile(archivePath, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector,
		MangaID:   bookmark.MangaID,
		TitleKey:  domain.ChapterTitleKey("Chapter 10", "en"),
		Title:     "Chapter 10",
		Path:      archivePath,
		PageCount: 32,
	}); err != nil {
		t.Fatal(err)
	}
	chapterID := bookmark.MangaID + "/chapter/10"
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []model.CachedChapter{{
		ID: chapterID, Title: "Chapter 10 last week", Language: "en",
	}}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, ""), scanner, t.TempDir(), filepath.Join(root, "library.sqlite"), filepath.Join(root, "downloads")).App()
	response, err := app.Test(httptest.NewRequest("GET", "/api/manga/chapters?connector=asurascans&mangaId="+url.QueryEscape(bookmark.MangaID)+"&cached=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("cached Asura chapter list status = %d", response.StatusCode)
	}
	defer response.Body.Close()
	var result struct {
		Total           int `json:"total"`
		DownloadedCount int `json:"downloadedCount"`
		Chapters        []struct {
			Title      string `json:"title"`
			Downloaded bool   `json:"downloaded"`
			PageCount  int    `json:"pageCount"`
		} `json:"chapters"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 || result.DownloadedCount != 1 || len(result.Chapters) != 1 {
		t.Fatalf("cached Asura chapter totals = %d total, %d downloaded, rows=%+v; want one downloaded chapter without an age-label duplicate", result.Total, result.DownloadedCount, result.Chapters)
	}
	if result.Chapters[0].Title != "Chapter 10" || !result.Chapters[0].Downloaded || result.Chapters[0].PageCount != 32 {
		t.Fatalf("cached Asura chapter = %+v; want downloaded Chapter 10 with 32 pages", result.Chapters[0])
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

func TestMangaChapterRouteDeduplicatesSameTitleKeyAndKeepsQueueAndReadState(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "mangadot", ConnectorName: "MangaDot", MangaID: "https://mangadot.net/manga/73446", Title: "Fixture Manga"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	chapterOneKey := domain.ChapterTitleKey("Chapter 1", "en")
	archivePath := filepath.Join(root, "Chapter 1.cbz")
	if err := os.WriteFile(archivePath, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: chapterOneKey, Title: "Chapter 1", Path: archivePath, PageCount: 75,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChapterReadState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1-old", chapterOneKey, "Chapter 1", true); err != nil {
		t.Fatal(err)
	}
	chapterTwoKey := domain.ChapterTitleKey("Chapter 2", "en")
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-2-new", "Chapter 2", "en", "queued", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []model.CachedChapter{
		{ID: "chapter-1-old", Title: "Chapter 1", Language: "en"},
		{ID: "chapter-1-new", Title: "Chapter 1", Language: "en"},
		{ID: "chapter-2-old", Title: "Chapter 2", Language: "en"},
		{ID: "chapter-2-new", Title: "Chapter 2", Language: "en"},
	}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, ""), scanner, t.TempDir(), filepath.Join(root, "library.sqlite"), filepath.Join(root, "downloads")).App()
	response, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/manga/chapters?connector=mangadot&mangaId="+url.QueryEscape(bookmark.MangaID)+"&cached=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("cached chapter list status = %d", response.StatusCode)
	}
	defer response.Body.Close()
	var result struct {
		Total           int `json:"total"`
		DownloadedCount int `json:"downloadedCount"`
		DownloadedPages int `json:"downloadedPageCount"`
		Chapters        []struct {
			ID         string `json:"id"`
			TitleKey   string `json:"titleKey"`
			Downloaded bool   `json:"downloaded"`
			Read       bool   `json:"read"`
			PageCount  int    `json:"pageCount"`
			QueueState string `json:"queueState"`
		} `json:"chapters"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 2 || result.DownloadedCount != 1 || len(result.Chapters) != 2 || result.DownloadedPages != 75 {
		t.Fatalf("chapter totals = %d total, %d downloaded, %d pages, rows=%+v; want two unique chapters and 75 pages", result.Total, result.DownloadedCount, result.DownloadedPages, result.Chapters)
	}
	byKey := make(map[string]struct {
		ID         string
		Downloaded bool
		Read       bool
		PageCount  int
		QueueState string
	}, len(result.Chapters))
	for _, chapter := range result.Chapters {
		byKey[chapter.TitleKey] = struct {
			ID         string
			Downloaded bool
			Read       bool
			PageCount  int
			QueueState string
		}{chapter.ID, chapter.Downloaded, chapter.Read, chapter.PageCount, chapter.QueueState}
	}
	chapterOne := byKey[chapterOneKey]
	if chapterOne.ID == "" || !chapterOne.Downloaded || !chapterOne.Read || chapterOne.PageCount != 75 {
		t.Fatalf("chapter 1 = %+v; want one downloaded/read row with saved page count", chapterOne)
	}
	chapterTwo := byKey[chapterTwoKey]
	if chapterTwo.ID != "chapter-2-new" || chapterTwo.QueueState != "queued" {
		t.Fatalf("chapter 2 = %+v; want queued source ID retained", chapterTwo)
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
