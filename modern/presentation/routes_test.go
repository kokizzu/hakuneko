package presentation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestStatusBookmarkSearchAndScanRequest(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Unknown","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	library := domain.NewLibrary(store, "legacy.json")
	scanner := domain.NewScanner(store, t.TempDir(), false, ".cbz")
	app := New(store, library, scanner, t.TempDir(), filepath.Join(t.TempDir(), "library.sqlite"), t.TempDir()).App()
	if err := store.SaveChapter(ctx, "fixture", "alpha", "chapter-1", "Needle Chapter 1", "en", "downloading", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "alpha", "chapter-2", "Needle Chapter 2", "en", "queued", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "alpha", "chapter-3", "Other Chapter 3", "en", "queued", "", ""); err != nil {
		t.Fatal(err)
	}

	statusResponse, err := app.Test(httptest.NewRequest("GET", "/api/status", nil))
	if err != nil {
		t.Fatal(err)
	}
	if statusResponse.StatusCode != 200 {
		t.Fatalf("status response = %d", statusResponse.StatusCode)
	}
	var status map[string]any
	if err := json.NewDecoder(statusResponse.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if status["scannerAvailable"] != false {
		t.Fatalf("scannerAvailable = %v for a bookmark with no installed adapter", status["scannerAvailable"])
	}
	scanStatus, ok := status["scan"].(map[string]any)
	if !ok || scanStatus["oneshotSkipped"] != float64(0) {
		t.Fatalf("scan one-shot skip metric = %v, want JSON field oneshotSkipped initialized to zero", status["scan"])
	}
	download, ok := status["download"].(map[string]any)
	if !ok || download["active"] != true || download["chapterTitle"] != "Needle Chapter 1" {
		t.Fatalf("active download summary = %v, want the persisted chapter title", status["download"])
	}
	coverage, ok := status["scannerCoverage"].(map[string]any)
	if !ok || coverage["unsupported"] != float64(1) {
		t.Fatalf("scanner coverage = %v, want one unsupported bookmark", status["scannerCoverage"])
	}
	unsupportedSources, ok := coverage["unsupportedSources"].([]any)
	if !ok || len(unsupportedSources) != 1 {
		t.Fatalf("unsupported source list = %v, want the fixture connector", coverage["unsupportedSources"])
	}

	bookmarkResponse, err := app.Test(httptest.NewRequest("GET", "/api/bookmarks?q=Alpha", nil))
	if err != nil {
		t.Fatal(err)
	}
	if bookmarkResponse.StatusCode != 200 {
		t.Fatalf("bookmark response = %d", bookmarkResponse.StatusCode)
	}
	var result struct {
		Total int `json:"total"`
	}
	if err := json.NewDecoder(bookmarkResponse.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 {
		t.Fatalf("search total = %d, want one", result.Total)
	}
	queueResponse, err := app.Test(httptest.NewRequest("GET", "/api/queue?q=needle", nil))
	if err != nil {
		t.Fatal(err)
	}
	if queueResponse.StatusCode != 200 {
		t.Fatalf("queue response = %d", queueResponse.StatusCode)
	}
	var queueResult struct {
		Items                  []model.ChapterQueueItem             `json:"items"`
		Total                  int                                  `json:"total"`
		ByConnector            []model.ChapterQueueConnectorSummary `json:"byConnector"`
		MaxConcurrentDownloads int                                  `json:"maxConcurrentDownloads"`
	}
	if err := json.NewDecoder(queueResponse.Body).Decode(&queueResult); err != nil {
		t.Fatal(err)
	}
	if queueResult.Total != 2 || len(queueResult.Items) != 2 {
		t.Fatalf("queue search = %+v, want two chapters matching Needle", queueResult)
	}
	if len(queueResult.ByConnector) != 1 || queueResult.ByConnector[0] != (model.ChapterQueueConnectorSummary{Connector: "fixture", QueuedChapters: 2, QueuedTitles: 1, Downloading: 1}) {
		t.Fatalf("queue connector summary = %+v, want fixture with two queued chapters, one queued title, and one active", queueResult.ByConnector)
	}
	if queueResult.MaxConcurrentDownloads != model.DefaultMaxConcurrentDownloads {
		t.Fatalf("queue max concurrency = %d, want %d", queueResult.MaxConcurrentDownloads, model.DefaultMaxConcurrentDownloads)
	}
	databaseUsageResponse, err := app.Test(httptest.NewRequest("GET", "/api/database/usage", nil))
	if err != nil {
		t.Fatal(err)
	}
	if databaseUsageResponse.StatusCode != 200 {
		t.Fatalf("database usage response = %d", databaseUsageResponse.StatusCode)
	}
	var databaseUsage model.DatabaseUsage
	if err := json.NewDecoder(databaseUsageResponse.Body).Decode(&databaseUsage); err != nil {
		t.Fatal(err)
	}
	if databaseUsage.DatabaseBytes <= 0 || len(databaseUsage.Tables) == 0 {
		t.Fatalf("database usage response = %+v, want database and table metrics", databaseUsage)
	}

	scanResponse, err := app.Test(httptest.NewRequest("POST", "/api/scan", nil))
	if err != nil {
		t.Fatal(err)
	}
	if scanResponse.StatusCode != 200 {
		t.Fatalf("scan response = %d", scanResponse.StatusCode)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		scan, err := store.ScanStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if scan.State == "complete" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("background scan did not reach complete state")
}

func TestBookmarkSearchMatchesQueryWordsAcrossTagsAndTitlePhrases(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []model.Bookmark{
		{Connector: "fixture", MangaID: "title", Title: "A B title"},
		{Connector: "fixture", MangaID: "tags", Title: "Tagged result", Tags: []string{"Tag A", "B C"}},
		{Connector: "fixture", MangaID: "partial", Title: "Partial tag result", Tags: []string{"A"}},
	}
	if added, err := store.AddBookmarks(ctx, bookmarks); err != nil || added != len(bookmarks) {
		t.Fatalf("AddBookmarks() = %d, %v; want %d bookmarks", added, err, len(bookmarks))
	}
	root := t.TempDir()
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, root, false, ".cbz"), root, filepath.Join(root, "library.sqlite"), root).App()
	response, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/bookmarks?q=A%20B%20C", nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("bookmark search status = %d", response.StatusCode)
	}
	defer response.Body.Close()
	var result struct {
		Items []model.Bookmark `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 || len(result.Items) != 1 || result.Items[0].MangaID != "tags" {
		t.Fatalf("three-word bookmark search = total %d, items %+v; want only the matching tag substrings", result.Total, result.Items)
	}
	response, err = app.Test(httptest.NewRequest(http.MethodGet, "/api/bookmarks?q=A%20B", nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("title phrase search status = %d", response.StatusCode)
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 2 {
		t.Fatalf("two-word bookmark search total = %d, want title phrase and tag match", result.Total)
	}
}

func TestDeletedTitleImportAndQueueShowDatedReadWarning(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark, err := domain.BookmarkFromURL("https://r34porn.net/comics/azulas-secret-pre-fight-ritual/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "chapter-1", "Chapter 1"); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteReadingProgress(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "chapter-1", "Chapter 1"); err != nil {
		t.Fatal(err)
	}
	deleted, _, err := store.RemoveBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, t.TempDir(), false, ".cbz"), t.TempDir(), filepath.Join(t.TempDir(), "library.sqlite"), t.TempDir()).App()
	importRequest := httptest.NewRequest("POST", "/api/bookmarks/import-urls", strings.NewReader(`{"text":"https://r34porn.net/comics/azulas-secret-pre-fight-ritual/"}`))
	importRequest.Header.Set("Content-Type", "application/json")
	importResponse, err := app.Test(importRequest)
	if err != nil {
		t.Fatal(err)
	}
	if importResponse.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(importResponse.Body)
		t.Fatalf("import response = %d: %s", importResponse.StatusCode, body)
	}
	var imported struct {
		Added   int `json:"added"`
		Invalid []struct {
			Error string `json:"error"`
		} `json:"invalid"`
	}
	if err := json.NewDecoder(importResponse.Body).Decode(&imported); err != nil {
		t.Fatal(err)
	}
	if imported.Added != 0 || len(imported.Invalid) != 1 || !strings.Contains(imported.Invalid[0].Error, "already read") || !strings.Contains(imported.Invalid[0].Error, deleted.DeletedAt.Format("2006-01-02")) {
		t.Fatalf("deleted-title import response = %+v; want a dated read warning", imported)
	}

	queueRequest := httptest.NewRequest("POST", "/api/manga/queue-chapters", strings.NewReader(`{"connector":"r34porn","mangaId":"https://r34porn.net/comics/azulas-secret-pre-fight-ritual/","chapterIds":["chapter-1"]}`))
	queueRequest.Header.Set("Content-Type", "application/json")
	queueResponse, err := app.Test(queueRequest)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(queueResponse.Body)
	if queueResponse.StatusCode != http.StatusConflict || !strings.Contains(string(body), "already read") || !strings.Contains(string(body), deleted.DeletedAt.Format("2006-01-02")) {
		t.Fatalf("deleted-title queue response = %d %s; want dated read warning", queueResponse.StatusCode, body)
	}
}

func TestBookmarkRemovalAPIPreviewsAndDeletesOnlySelectedFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	chapterPath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-1", Title: "Chapter 1", Path: chapterPath,
	}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, downloadDir, false, ".cbz")
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, downloadDir, filepath.Join(root, "library.sqlite"), root).App()
	previewRequest := httptest.NewRequest("GET", "/api/bookmarks/removal-preview?connector=fixture&mangaId=alpha", nil)
	previewResponse, err := app.Test(previewRequest)
	if err != nil {
		t.Fatal(err)
	}
	if previewResponse.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(previewResponse.Body)
		t.Fatalf("removal preview = %d: %s", previewResponse.StatusCode, body)
	}
	var preview struct {
		Files []string `json:"files"`
	}
	if err := json.NewDecoder(previewResponse.Body).Decode(&preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Files) != 1 || preview.Files[0] != chapterPath {
		t.Fatalf("removal preview files = %v; want exactly %s", preview.Files, chapterPath)
	}
	requestBody, err := json.Marshal(map[string]any{
		"connector": "fixture", "mangaId": "alpha", "expectedFiles": preview.Files, "reason": "Already read; removing it from my library",
	})
	if err != nil {
		t.Fatal(err)
	}
	removeRequest := httptest.NewRequest("DELETE", "/api/bookmarks", strings.NewReader(string(requestBody)))
	removeRequest.Header.Set("Content-Type", "application/json")
	removeResponse, err := app.Test(removeRequest)
	if err != nil {
		t.Fatal(err)
	}
	if removeResponse.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(removeResponse.Body)
		t.Fatalf("bookmark removal = %d: %s", removeResponse.StatusCode, body)
	}
	if _, err := os.Stat(chapterPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("previewed chapter still exists; stat error = %v", err)
	}
	if deleted, found, err := store.GetDeletedTitle(ctx, "fixture", "alpha"); err != nil || !found || deleted.Reason != "Already read; removing it from my library" {
		t.Fatalf("removal did not persist deletion record; found=%v error=%v", found, err)
	}
}

func TestBookmarkDetachAPIUnbookmarksAndPreservesFilesAndProgress(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "ch-4", "chapter-4", "Chapter 4", 31); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	chapterPath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 4.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-4", Title: "Chapter 4", Path: chapterPath}); err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, downloadDir, false, ".cbz"), t.TempDir(), filepath.Join(root, "library.sqlite"), root).App()
	requestBody, err := json.Marshal(map[string]any{
		"connector": "fixture", "mangaId": "alpha", "reason": "Moved to a verified alternate connector", "expectedFiles": []string{chapterPath},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/api/bookmarks/detach", strings.NewReader(string(requestBody)))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("detach response = %d: %s", response.StatusCode, body)
	}
	var detached struct {
		Detached          bool     `json:"detached"`
		LastReadStatus    string   `json:"lastReadStatus"`
		LastReadPage      int      `json:"lastReadPage"`
		PreservedChapters int      `json:"preservedChapters"`
		PreservedFiles    []string `json:"preservedFiles"`
	}
	if err := json.NewDecoder(response.Body).Decode(&detached); err != nil {
		t.Fatal(err)
	}
	if !detached.Detached || detached.LastReadStatus != model.ReadingStatusStarted || detached.LastReadPage != 31 || detached.PreservedChapters != 1 || len(detached.PreservedFiles) != 1 || detached.PreservedFiles[0] != chapterPath {
		t.Fatalf("detach response = %+v", detached)
	}
	if _, err := os.Stat(chapterPath); err != nil {
		t.Fatalf("detach deleted the local chapter file: %v", err)
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("bookmark remains after detach: %v", err)
	}
	deleted, found, err := store.GetDeletedTitle(ctx, "fixture", "alpha")
	if err != nil || !found || deleted.LastReadPage != 31 || deleted.LastReadStatus != model.ReadingStatusStarted || len(deleted.PreservedFiles) != 1 {
		t.Fatalf("detached history = %+v, found=%v, error=%v", deleted, found, err)
	}
}

func TestBookmarkRemovalRequiresAReasonBeforeDeleting(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	chapterPath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-1", Title: "Chapter 1", Path: chapterPath}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, downloadDir, false, ".cbz")
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, downloadDir, filepath.Join(root, "library.sqlite"), root).App()
	previewRequest := httptest.NewRequest("GET", "/api/bookmarks/removal-preview?connector=fixture&mangaId=alpha", nil)
	previewResponse, err := app.Test(previewRequest)
	if err != nil {
		t.Fatal(err)
	}
	var preview struct {
		Files []string `json:"files"`
	}
	if err := json.NewDecoder(previewResponse.Body).Decode(&preview); err != nil {
		t.Fatal(err)
	}
	requestBody, err := json.Marshal(map[string]any{"connector": "fixture", "mangaId": "alpha", "expectedFiles": preview.Files})
	if err != nil {
		t.Fatal(err)
	}
	removeRequest := httptest.NewRequest("DELETE", "/api/bookmarks", strings.NewReader(string(requestBody)))
	removeRequest.Header.Set("Content-Type", "application/json")
	removeResponse, err := app.Test(removeRequest)
	if err != nil {
		t.Fatal(err)
	}
	if removeResponse.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty-reason removal status = %d; want %d", removeResponse.StatusCode, http.StatusBadRequest)
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); err != nil {
		t.Fatalf("bookmark was removed without a reason: %v", err)
	}
	if _, err := os.Stat(chapterPath); err != nil {
		t.Fatalf("file was removed without a reason: %v", err)
	}
}

func TestSortBookmarksAndDownloadedFilters(t *testing.T) {
	alphaDownloadedAt := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	betaDownloadedAt := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)
	alphaLastReadAt := time.Date(2026, 2, 20, 0, 0, 0, 0, time.UTC)
	betaLastReadAt := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	items := []model.Bookmark{
		{Title: "Alpha", Connector: "fixture", MangaID: "a", DownloadedChapters: 1, DownloadedBytes: 10, ImportedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), LastDownloadedAt: &alphaDownloadedAt, LastReadAt: &alphaLastReadAt, KnownChapters: 2},
		{Title: "Beta", Connector: "fixture", MangaID: "b", DownloadedChapters: 3, DownloadedBytes: 30, ImportedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), LastDownloadedAt: &betaDownloadedAt, LastReadAt: &betaLastReadAt, KnownChapters: 3, FullyDownloaded: true},
		{Title: "Gamma", Connector: "other", MangaID: "c", DownloadedChapters: 0, DownloadedBytes: 0, ImportedAt: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)},
	}
	sortBookmarks(items, "downloaded", "desc")
	if items[0].Title != "Beta" || items[1].Title != "Alpha" || items[2].Title != "Gamma" {
		t.Fatalf("downloaded-desc order = %q, %q, %q", items[0].Title, items[1].Title, items[2].Title)
	}
	sortBookmarks(items, "source", "asc")
	if items[0].Title != "Alpha" || items[1].Title != "Beta" || items[2].Title != "Gamma" {
		t.Fatalf("source-asc order = %q, %q, %q", items[0].Title, items[1].Title, items[2].Title)
	}
	for _, item := range items {
		if item.KnownChapters > 0 && item.DownloadedChapters >= item.KnownChapters {
			item.FullyDownloaded = true
		}
	}
	if !items[1].FullyDownloaded {
		t.Fatalf("Beta should be classified as fully downloaded: %+v", items[1])
	}
	sortBookmarks(items, "lastDownloaded", "desc")
	if items[0].Title != "Beta" || items[1].Title != "Alpha" || items[2].Title != "Gamma" {
		t.Fatalf("last-downloaded-desc order = %q, %q, %q", items[0].Title, items[1].Title, items[2].Title)
	}
	sortBookmarks(items, "lastRead", "desc")
	if items[0].Title != "Beta" || items[1].Title != "Alpha" || items[2].Title != "Gamma" {
		t.Fatalf("last-read-desc order = %q, %q, %q", items[0].Title, items[1].Title, items[2].Title)
	}
}

func TestSortBookmarksDownloadedRatioThenPageCount(t *testing.T) {
	items := []model.Bookmark{
		{Title: "Zulu half 100p", DownloadedChapters: 1, KnownChapters: 2, DownloadedPages: 100, PageCountsReady: true},
		{Title: "Beta one 10p", DownloadedChapters: 1, KnownChapters: 1, DownloadedPages: 10, PageCountsReady: true},
		{Title: "Alpha one 50p", DownloadedChapters: 1, KnownChapters: 1, DownloadedPages: 50, PageCountsReady: true},
	}

	sortBookmarks(items, "downloaded", "desc")
	if got := []string{items[0].Title, items[1].Title, items[2].Title}; !reflect.DeepEqual(got, []string{"Alpha one 50p", "Beta one 10p", "Zulu half 100p"}) {
		t.Fatalf("downloaded-desc order = %q; want progress ratio first, then page count descending", got)
	}

	sortBookmarks(items, "downloaded", "asc")
	if got := []string{items[0].Title, items[1].Title, items[2].Title}; !reflect.DeepEqual(got, []string{"Zulu half 100p", "Beta one 10p", "Alpha one 50p"}) {
		t.Fatalf("downloaded-asc order = %q; want progress ratio first, then page count ascending", got)
	}
}

func TestSortBookmarksByRatingKeepsUnratedTitlesLastInBothDirections(t *testing.T) {
	low, high := 8.25, 9.50
	items := []model.Bookmark{
		{Title: "Z Unrated"},
		{Title: "High", Rating: &high},
		{Title: "A Unrated"},
		{Title: "Low", Rating: &low},
	}
	sortBookmarks(items, "rating", "asc")
	if got := []string{items[0].Title, items[1].Title, items[2].Title, items[3].Title}; strings.Join(got, ",") != "Low,High,A Unrated,Z Unrated" {
		t.Fatalf("rating ascending order = %v", got)
	}
	sortBookmarks(items, "rating", "desc")
	if got := []string{items[0].Title, items[1].Title, items[2].Title, items[3].Title}; strings.Join(got, ",") != "High,Low,A Unrated,Z Unrated" {
		t.Fatalf("rating descending order = %v", got)
	}
}

func TestBookmarkDownloadFiltersRequireMatchingCachedChapterFiles(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	data := []byte(`[
  {"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}},
  {"title":{"connector":"Fixture","manga":"Beta"},"key":{"connector":"fixture","manga":"beta"}},
  {"title":{"connector":"Fixture","manga":"Gamma"},"key":{"connector":"fixture","manga":"gamma"}}
]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", data); err != nil {
		t.Fatal(err)
	}
	alpha := []model.CachedChapter{{ID: "a1", Title: "Chapter 1", Language: "en"}, {ID: "a2", Title: "Chapter 2", Language: "en"}}
	beta := []model.CachedChapter{{ID: "b1", Title: "Chapter 1", Language: "en"}, {ID: "b2", Title: "Chapter 2", Language: "en"}}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", alpha); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "beta", beta); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, t.TempDir(), false, ".cbz")
	server := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), "", t.TempDir())
	server.diskUsage = diskUsageCache{
		loaded:   true,
		loadedAt: time.Now(),
		report:   diskUsageReport{DownloadedReady: true},
		byTitle: map[string]model.DownloadedUsage{
			downloadUsageKey("fixture", "alpha"): {Bytes: 200, Chapters: 2, Pages: 42, PageCountedChapters: 2},
			downloadUsageKey("fixture", "beta"):  {Bytes: 100, Chapters: 2, Pages: 13, PageCountedChapters: 1},
		},
		byChapter: map[string]map[string]struct{}{
			downloadUsageKey("fixture", "alpha"): {
				domain.ChapterTitleKey("Chapter 1", "en"): {},
				domain.ChapterTitleKey("Chapter 2", "en"): {},
			},
			downloadUsageKey("fixture", "beta"): {
				domain.ChapterTitleKey("Chapter 1", "en"):           {},
				domain.ChapterTitleKey("A different chapter", "en"): {},
			},
		},
	}
	app := server.App()
	request := func(path string) struct {
		Items []model.Bookmark `json:"items"`
		Total int              `json:"total"`
	} {
		t.Helper()
		response, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, response.StatusCode)
		}
		var result struct {
			Items []model.Bookmark `json:"items"`
			Total int              `json:"total"`
		}
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	full := request("/api/bookmarks?downloaded=full&sort=size&direction=desc")
	if full.Total != 1 || len(full.Items) != 1 || full.Items[0].MangaID != "alpha" || !full.Items[0].FullyDownloaded {
		t.Fatalf("fully downloaded results = %+v, want only Alpha with exact chapter-key coverage", full)
	}
	if item := full.Items[0]; item.DownloadedPages != 42 || item.PendingPageCounts != 0 || !item.PageCountsReady {
		t.Fatalf("Alpha page totals = %d pages, %d pending, ready=%v; want 42 pages and complete counts", item.DownloadedPages, item.PendingPageCounts, item.PageCountsReady)
	}
	partial := request("/api/bookmarks?downloaded=some&sort=size&direction=desc")
	if partial.Total != 2 || len(partial.Items) != 2 || partial.Items[0].MangaID != "alpha" || partial.Items[1].MangaID != "beta" {
		t.Fatalf("downloaded results = %+v, want Alpha then Beta by measured bytes", partial)
	}
	if item := partial.Items[1]; item.DownloadedPages != 13 || item.PendingPageCounts != 1 || item.PageCountsReady {
		t.Fatalf("Beta page totals = %d pages, %d pending, ready=%v; want 13 counted pages and one pending count", item.DownloadedPages, item.PendingPageCounts, item.PageCountsReady)
	}
	notDownloaded := request("/api/bookmarks?downloaded=none")
	if notDownloaded.Total != 1 || len(notDownloaded.Items) != 1 || notDownloaded.Items[0].MangaID != "gamma" {
		t.Fatalf("not-downloaded results = %+v, want only Gamma", notDownloaded)
	}
}

func TestBookmarkReadingFiltersAndNewChaptersResetFinished(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []model.Bookmark{
		{Connector: "fixture", MangaID: "alpha", Title: "Alpha"},
		{Connector: "fixture", MangaID: "beta", Title: "Beta"},
		{Connector: "fixture", MangaID: "gamma", Title: "Gamma"},
	}
	if _, err := store.AddBookmarks(ctx, bookmarks); err != nil {
		t.Fatal(err)
	}
	alphaChapters := []model.CachedChapter{
		{ID: "alpha-1", Title: "Chapter 1", Language: "en"},
		{ID: "alpha-2", Title: "Chapter 2", Language: "en"},
		{ID: "alpha-10", Title: "Chapter 10", Language: "en"},
	}
	betaChapters := []model.CachedChapter{
		{ID: "beta-1", Title: "Chapter 1", Language: "en"},
		{ID: "beta-2", Title: "Chapter 2", Language: "en"},
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", alphaChapters); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "beta", betaChapters); err != nil {
		t.Fatal(err)
	}
	alphaKey := domain.ChapterTitleKey("Chapter 10", "en")
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "alpha-10", alphaKey, "Chapter 10", 12); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteReadingProgressAtPage(ctx, "fixture", "alpha", "alpha-10", alphaKey, "Chapter 10", 12); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "beta", "beta-1", domain.ChapterTitleKey("Chapter 1", "en"), "Chapter 1", 4); err != nil {
		t.Fatal(err)
	}
	server := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, t.TempDir(), false, ".cbz"), t.TempDir(), "", t.TempDir())
	server.diskUsage = diskUsageCache{
		loaded: true, loadedAt: time.Now(), report: diskUsageReport{DownloadedReady: true},
		byTitle: map[string]model.DownloadedUsage{}, byChapter: map[string]map[string]struct{}{},
	}
	app := server.App()
	request := func(readingFilter string) struct {
		Items []struct {
			MangaID      string `json:"mangaId"`
			ReadingState string `json:"readingState"`
		} `json:"items"`
		Total int `json:"total"`
	} {
		t.Helper()
		response, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/bookmarks?reading="+url.QueryEscape(readingFilter), nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET reading=%s returned %d", readingFilter, response.StatusCode)
		}
		var result struct {
			Items []struct {
				MangaID      string `json:"mangaId"`
				ReadingState string `json:"readingState"`
			} `json:"items"`
			Total int `json:"total"`
		}
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	finished := request("finished")
	if finished.Total != 1 || len(finished.Items) != 1 || finished.Items[0].MangaID != "alpha" || finished.Items[0].ReadingState != bookmarkReadingFinished {
		t.Fatalf("finished filter = %+v, want Alpha completed at latest chapter 10", finished)
	}
	started := request("started")
	if started.Total != 1 || len(started.Items) != 1 || started.Items[0].MangaID != "beta" || started.Items[0].ReadingState != bookmarkReadingStarted {
		t.Fatalf("started filter = %+v, want only Beta", started)
	}
	notFinished := request("not-finished")
	if notFinished.Total != 2 || len(notFinished.Items) != 2 {
		t.Fatalf("not-finished filter = %+v, want Beta and unread Gamma", notFinished)
	}
	neverStarted := request("never-started")
	if neverStarted.Total != 1 || len(neverStarted.Items) != 1 || neverStarted.Items[0].MangaID != "gamma" || neverStarted.Items[0].ReadingState != bookmarkReadingNotStarted {
		t.Fatalf("never-started filter = %+v, want only unread Gamma", neverStarted)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", append(alphaChapters, model.CachedChapter{ID: "alpha-11", Title: "Chapter 11", Language: "en"})); err != nil {
		t.Fatal(err)
	}
	finished = request("finished")
	if finished.Total != 0 || len(finished.Items) != 0 {
		t.Fatalf("finished filter after a new chapter = %+v, want no finished titles", finished)
	}
	started = request("started")
	if started.Total != 2 || len(started.Items) != 2 {
		t.Fatalf("started filter after a new chapter = %+v, want Alpha and Beta", started)
	}
	for _, item := range started.Items {
		if item.MangaID == "alpha" && item.ReadingState != bookmarkReadingStarted {
			t.Fatalf("Alpha status after adding Chapter 11 = %q, want started", item.ReadingState)
		}
	}
}

func TestNHentaiLegacyDownloadIsOneShotForFilterAndLastRead(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/527316/", Title: "Example gallery title"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []model.CachedChapter{{ID: "527316", Title: "Oneshot", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	chapterPath := filepath.Join(t.TempDir(), "legacy.cbz")
	if err := os.WriteFile(chapterPath, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyTitleKey := domain.ChapterTitleKey(bookmark.Title, "")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: legacyTitleKey,
		Title: bookmark.Title, Path: chapterPath,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, bookmark.Connector, bookmark.MangaID, "527316", legacyTitleKey, bookmark.Title); err != nil {
		t.Fatal(err)
	}

	server := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, t.TempDir(), false, ".cbz"), t.TempDir(), "", t.TempDir())
	server.diskUsage = diskUsageCache{
		loaded: true,
		report: diskUsageReport{DownloadedReady: true},
		byTitle: map[string]model.DownloadedUsage{
			downloadUsageKey(bookmark.Connector, bookmark.MangaID): {Chapters: 1},
		},
		byChapter: map[string]map[string]struct{}{
			downloadUsageKey(bookmark.Connector, bookmark.MangaID): {legacyTitleKey: {}},
		},
	}
	app := server.App()
	fullResponse, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/bookmarks?connector=nhentai&downloaded=full", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer fullResponse.Body.Close()
	var full struct {
		Items []model.Bookmark `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.NewDecoder(fullResponse.Body).Decode(&full); err != nil {
		t.Fatal(err)
	}
	if full.Total != 1 || len(full.Items) != 1 || !full.Items[0].FullyDownloaded {
		t.Fatalf("nHentai fully-downloaded filter = %+v; want the legacy saved gallery", full)
	}

	chapterURL := "/api/manga/chapters?connector=nhentai&mangaId=" + url.QueryEscape(bookmark.MangaID)
	chapterResponse, err := app.Test(httptest.NewRequest(http.MethodGet, chapterURL, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer chapterResponse.Body.Close()
	var result struct {
		Chapters []mangaChapterResponse `json:"chapters"`
		LastRead *model.ReadingProgress `json:"lastRead"`
	}
	if err := json.NewDecoder(chapterResponse.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	canonicalTitleKey := domain.ChapterTitleKey("Oneshot", "en")
	if len(result.Chapters) != 1 || result.Chapters[0].Title != "Oneshot" || !result.Chapters[0].Downloaded || result.Chapters[0].TitleKey != canonicalTitleKey {
		t.Fatalf("nHentai chapter rows = %+v; want one downloaded Oneshot", result.Chapters)
	}
	if result.LastRead == nil || result.LastRead.ChapterTitle != "Oneshot" || result.LastRead.TitleKey != canonicalTitleKey || result.LastRead.ChapterID != "527316" {
		t.Fatalf("nHentai last-read marker = %+v; want canonical Oneshot marker", result.LastRead)
	}
}

func TestSettingsExposeIndependentRateLimitSkipWindow(t *testing.T) {
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scanner := domain.NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.SetConnectorRetryDelay(336 * time.Hour)
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), filepath.Join(t.TempDir(), "library.sqlite"), t.TempDir()).App()

	getSettings := func() struct {
		ConnectorRetryHours int `json:"connectorRetryHours"`
		RateLimitSkipHours  int `json:"rateLimitSkipHours"`
	} {
		t.Helper()
		response, err := app.Test(httptest.NewRequest("GET", "/api/settings", nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("settings response = %d", response.StatusCode)
		}
		var settings struct {
			ConnectorRetryHours int `json:"connectorRetryHours"`
			RateLimitSkipHours  int `json:"rateLimitSkipHours"`
		}
		if err := json.NewDecoder(response.Body).Decode(&settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	settings := getSettings()
	if settings.ConnectorRetryHours != 336 || settings.RateLimitSkipHours != 24 {
		t.Fatalf("default settings = %+v, want retry 336h and rate-limit skip 24h", settings)
	}

	updateRequest := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"rateLimitSkipHours":6}`))
	updateRequest.Header.Set("Content-Type", "application/json")
	response, err := app.Test(updateRequest)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("rate-limit settings update = %d", response.StatusCode)
	}
	_ = response.Body.Close()
	settings = getSettings()
	if settings.ConnectorRetryHours != 336 || settings.RateLimitSkipHours != 6 || scanner.RateLimitSkipDelay() != 6*time.Hour {
		t.Fatalf("saved settings = %+v, scanner delay = %s; connector retry must remain 336h", settings, scanner.RateLimitSkipDelay())
	}
	if scanner.ConnectorRetryDelay() != 336*time.Hour {
		t.Fatalf("connector retry delay changed to %s", scanner.ConnectorRetryDelay())
	}

	updateRequest = httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"rateLimitSkipHours":8761}`))
	updateRequest.Header.Set("Content-Type", "application/json")
	response, err = app.Test(updateRequest)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 400 {
		t.Fatalf("out-of-range rate-limit setting response = %d, want 400", response.StatusCode)
	}
	_ = response.Body.Close()
	if got := getSettings().RateLimitSkipHours; got != 6 {
		t.Fatalf("invalid setting changed stored rate-limit window to %d hours", got)
	}
}

func TestReaderProgressAPIStoresLastChapterPerBookmark(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, t.TempDir(), false, ".cbz"), t.TempDir(), filepath.Join(t.TempDir(), "library.sqlite"), t.TempDir()).App()

	request := httptest.NewRequest("POST", "/api/reader/progress", strings.NewReader(`{"connector":"fixture","mangaId":"alpha","chapterId":"chapter-7","titleKey":"chapter 7 lang en","title":"Chapter 7","page":7}`))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("record reading progress response = %d", response.StatusCode)
	}
	var startedProgress struct {
		Progress struct {
			Status string `json:"status"`
			Page   int    `json:"page"`
		} `json:"progress"`
	}
	if err := json.NewDecoder(response.Body).Decode(&startedProgress); err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if startedProgress.Progress.Status != model.ReadingStatusStarted || startedProgress.Progress.Page != 7 {
		t.Fatalf("opening a chapter status = %q; want started", startedProgress.Progress.Status)
	}
	progressResponse, err := app.Test(httptest.NewRequest("GET", "/api/reader/progress?connector=fixture&mangaId=alpha", nil))
	if err != nil || progressResponse.StatusCode != 200 {
		t.Fatalf("get reading progress response = %v, error = %v", progressResponse, err)
	}
	var resumedProgress struct {
		Progress model.ReadingProgress `json:"progress"`
	}
	if err := json.NewDecoder(progressResponse.Body).Decode(&resumedProgress); err != nil || resumedProgress.Progress.Page != 7 {
		t.Fatalf("get reading progress = %+v, error = %v; want page 7", resumedProgress.Progress, err)
	}
	_ = progressResponse.Body.Close()

	bookmarkResponse, err := app.Test(httptest.NewRequest("GET", "/api/bookmarks?q=Alpha", nil))
	if err != nil {
		t.Fatal(err)
	}
	if bookmarkResponse.StatusCode != 200 {
		t.Fatalf("bookmark response = %d", bookmarkResponse.StatusCode)
	}
	var bookmarkList struct {
		Items []model.Bookmark `json:"items"`
	}
	if err := json.NewDecoder(bookmarkResponse.Body).Decode(&bookmarkList); err != nil {
		t.Fatal(err)
	}
	_ = bookmarkResponse.Body.Close()
	if len(bookmarkList.Items) != 1 || bookmarkList.Items[0].LastReadChapter != "Chapter 7" || bookmarkList.Items[0].LastReadChapterID != "chapter-7" || bookmarkList.Items[0].LastReadStatus != model.ReadingStatusStarted || bookmarkList.Items[0].LastReadPage != 7 {
		t.Fatalf("bookmark list reading progress = %+v", bookmarkList.Items)
	}

	tooEarlyRequest := httptest.NewRequest("POST", "/api/reader/progress", strings.NewReader(`{"connector":"fixture","mangaId":"alpha","chapterId":"chapter-7","titleKey":"chapter 7 lang en","title":"Chapter 7","status":"read","page":7,"pageCount":8}`))
	tooEarlyRequest.Header.Set("Content-Type", "application/json")
	tooEarlyResponse, err := app.Test(tooEarlyRequest)
	if err != nil || tooEarlyResponse.StatusCode != 400 {
		t.Fatalf("early completion response = %v, error = %v; want 400", tooEarlyResponse, err)
	}
	_ = tooEarlyResponse.Body.Close()

	completeRequest := httptest.NewRequest("POST", "/api/reader/progress", strings.NewReader(`{"connector":"fixture","mangaId":"alpha","chapterId":"chapter-7","titleKey":"chapter 7 lang en","title":"Chapter 7","status":"read","page":8,"pageCount":8}`))
	completeRequest.Header.Set("Content-Type", "application/json")
	completeResponse, err := app.Test(completeRequest)
	if err != nil {
		t.Fatal(err)
	}
	var completedProgress struct {
		Progress model.ReadingProgress `json:"progress"`
	}
	if completeResponse.StatusCode != 200 || json.NewDecoder(completeResponse.Body).Decode(&completedProgress) != nil || completedProgress.Progress.Status != model.ReadingStatusRead {
		t.Fatalf("completing final page response = %d, progress = %+v", completeResponse.StatusCode, completedProgress.Progress)
	}
	_ = completeResponse.Body.Close()

	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-7", "chapter 7 lang en", "Chapter 7"); err != nil {
		t.Fatal(err)
	}
	progress, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
	if err != nil || !found || progress.Status != model.ReadingStatusRead {
		t.Fatalf("reopening a completed chapter progress = %+v, found %v, error %v", progress, found, err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "chapter-8", "chapter 8 lang en", "Chapter 8", 7); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []model.CachedChapter{
		{ID: "chapter-7", Title: "Chapter 7", Language: "en"},
		{ID: "chapter-8", Title: "Chapter 8", Language: "en"},
	}); err != nil {
		t.Fatal(err)
	}

	markChapterRead := httptest.NewRequest(http.MethodPut, "/api/manga/chapter-read", strings.NewReader(`{"connector":"fixture","mangaId":"alpha","chapterId":"chapter-8","titleKey":"chapter 8 lang en","title":"Chapter 8","read":true}`))
	markChapterRead.Header.Set("Content-Type", "application/json")
	markChapterReadResponse, err := app.Test(markChapterRead)
	if err != nil || markChapterReadResponse.StatusCode != http.StatusOK {
		t.Fatalf("mark chapter read response = %v, error = %v; want 200", markChapterReadResponse, err)
	}
	_ = markChapterReadResponse.Body.Close()

	chapterResponse, err := app.Test(httptest.NewRequest("GET", "/api/manga/chapters?connector=fixture&mangaId=alpha", nil))
	if err != nil {
		t.Fatal(err)
	}
	if chapterResponse.StatusCode != 200 {
		t.Fatalf("manga chapters response = %d", chapterResponse.StatusCode)
	}
	var chapterList struct {
		Chapters []mangaChapterResponse `json:"chapters"`
		LastRead *model.ReadingProgress `json:"lastRead"`
	}
	if err := json.NewDecoder(chapterResponse.Body).Decode(&chapterList); err != nil {
		t.Fatal(err)
	}
	_ = chapterResponse.Body.Close()
	if chapterList.LastRead == nil || chapterList.LastRead.ChapterTitle != "Chapter 8" || chapterList.LastRead.Status != model.ReadingStatusStarted {
		t.Fatalf("chapter list lastRead = %+v, want Chapter 8 in started state", chapterList.LastRead)
	}
	if chapterList.LastRead.Page != 7 {
		t.Fatalf("manual chapter read changed the last-read page to %d; want 7", chapterList.LastRead.Page)
	}
	var chapterEight mangaChapterResponse
	for _, chapter := range chapterList.Chapters {
		if chapter.TitleKey == "chapter 8 lang en" {
			chapterEight = chapter
			break
		}
	}
	if !chapterEight.Read {
		t.Fatalf("chapter 8 read state = %+v; want read while title-level progress remains started", chapterEight)
	}
}

func TestLiveReaderPreviewPageUsesSourceReferer(t *testing.T) {
	wantReferer := "https://asurascans.com/comics/example-ce13e3a9/chapter/1"
	var gotReferer string
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReferer = r.Header.Get("Referer")
		w.Header().Set("Content-Type", "image/webp")
		_, _ = io.WriteString(w, "image bytes")
	}))
	defer imageServer.Close()

	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(context.Background(), "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, t.TempDir(), false, ".cbz")
	server := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), "library.sqlite", t.TempDir())
	server.cacheReaderPreviewPages("fixture", "alpha", "chapter-1", []domain.Page{{URL: imageServer.URL, Referer: wantReferer}})
	app := server.App()

	response, err := app.Test(httptest.NewRequest("GET", "/api/reader/preview-page?connector=fixture&mangaId=alpha&chapterId=chapter-1&index=0", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get("Content-Type") != "image/webp" {
		t.Fatalf("preview response = status %d, content-type %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "image bytes" || gotReferer != wantReferer {
		t.Fatalf("preview data = %q, source Referer = %q", data, gotReferer)
	}
}
