package presentation

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestEncodeCoverJPEGResizesToThumbnailBounds(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 1200, 1800))
	draw.Draw(source, source.Bounds(), &image.Uniform{C: color.RGBA{R: 80, G: 120, B: 180, A: 255}}, image.Point{}, draw.Src)
	var input bytes.Buffer
	if err := png.Encode(&input, source); err != nil {
		t.Fatal(err)
	}

	encoded, err := encodeCoverJPEG(input.Bytes())
	if err != nil {
		t.Fatalf("encodeCoverJPEG() error = %v", err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("cached cover is not a JPEG: %v", err)
	}
	if config.Width > maxCoverWidth || config.Height > maxCoverHeight {
		t.Fatalf("cached cover size = %dx%d; max is %dx%d", config.Width, config.Height, maxCoverWidth, maxCoverHeight)
	}
	if config.Width != 320 || config.Height != 480 {
		t.Fatalf("cached cover size = %dx%d; want 320x480", config.Width, config.Height)
	}
}

func TestCoverSourceDimensionsAcceptsReportedHighResolutionPage(t *testing.T) {
	if !coverSourceDimensionsAllowed(5082, 7200) {
		t.Fatal("cover limit rejected the reported 5082x7200 source page")
	}
	if coverSourceDimensionsAllowed(7500, 7500) {
		t.Fatal("cover limit accepted a source page above 50 megapixels")
	}
}

func TestEncodeCoverJPEGCropsVeryTallCoverAtTop(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 100, 1000))
	draw.Draw(source, image.Rect(0, 0, 100, 200), &image.Uniform{C: color.RGBA{R: 230, G: 30, B: 20, A: 255}}, image.Point{}, draw.Src)
	draw.Draw(source, image.Rect(0, 200, 100, 1000), &image.Uniform{C: color.RGBA{R: 20, G: 40, B: 230, A: 255}}, image.Point{}, draw.Src)
	var input bytes.Buffer
	if err := png.Encode(&input, source); err != nil {
		t.Fatal(err)
	}

	encoded, err := encodeCoverJPEG(input.Bytes())
	if err != nil {
		t.Fatalf("encodeCoverJPEG() error = %v", err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Dx() != 100 || decoded.Bounds().Dy() != 150 {
		t.Fatalf("cropped cover size = %dx%d; want 100x150", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}
	center := color.RGBAModel.Convert(decoded.At(50, 75)).(color.RGBA)
	if center.R < 150 || center.B > 100 {
		t.Fatalf("cropped cover center color = %v; want top red region, not lower blue region", center)
	}
}

func TestEncodeCoverJPEGRejectsNonImageData(t *testing.T) {
	if _, err := encodeCoverJPEG([]byte("not an image")); err == nil {
		t.Fatal("encodeCoverJPEG() accepted non-image data")
	}
}

func TestMangaCoverRouteServesCachedCoverWithoutUpstreamRequest(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/123456/", Title: "Fixture title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	server := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, root, false, ".cbz"), t.TempDir(), databasePath, root)
	encoded, err := encodeCoverJPEG(testCoverPNG(t, 800, 1200))
	if err != nil {
		t.Fatal(err)
	}
	cachePath, _ := server.mangaCoverCachePath(bookmark.Connector, bookmark.MangaID, "")
	if err := writeCachedCover(cachePath, encoded); err != nil {
		t.Fatal(err)
	}
	query := url.Values{"connector": {bookmark.Connector}, "mangaId": {bookmark.MangaID}}
	response, err := server.App().Test(httptest.NewRequest("GET", "/api/manga/cover?"+query.Encode(), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		var payload map[string]any
		_ = json.NewDecoder(response.Body).Decode(&payload)
		t.Fatalf("cover status = %d, body=%v", response.StatusCode, payload)
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "image/jpeg" {
		t.Fatalf("cover content type = %q; want image/jpeg", contentType)
	}
	if cacheControl := response.Header.Get("Cache-Control"); cacheControl != "private, no-cache" {
		t.Fatalf("cover cache-control = %q; want browser revalidation so refreshed covers appear immediately", cacheControl)
	}
	body, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	var served bytes.Buffer
	if _, err := served.ReadFrom(response.Body); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(served.Bytes(), body) {
		t.Fatal("cover endpoint did not serve the cached cover.jpg")
	}
}

func TestMangaCoverRouteServesDownloadedChapterSelectedByTitleKey(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	downloadDir := filepath.Join(root, "downloads")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	chapters := []struct {
		title string
		page  []byte
	}{
		{title: "Chapter 1", page: testCoverPNG(t, 12, 18)},
		{title: "Chapter 2", page: testCoverPNG(t, 24, 36)},
	}
	for _, chapter := range chapters {
		archivePath := filepath.Join(downloadDir, "Alpha", chapter.title+".cbz")
		writePresentationCoverCBZ(t, archivePath, chapter.page)
		if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
			Connector: bookmark.Connector,
			MangaID:   bookmark.MangaID,
			TitleKey:  domain.ChapterTitleKey(chapter.title, "en"),
			Title:     chapter.title,
			Path:      archivePath,
			PageCount: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	server := New(store, domain.NewLibrary(store, filepath.Join(root, "legacy.json")), domain.NewScanner(store, downloadDir, false, ".cbz"), t.TempDir(), databasePath, downloadDir)
	requestCover := func(chapterID, titleKey string) []byte {
		t.Helper()
		query := url.Values{"connector": {bookmark.Connector}, "mangaId": {bookmark.MangaID}}
		if chapterID != "" {
			query.Set("chapterId", chapterID)
		}
		if titleKey != "" {
			query.Set("titleKey", titleKey)
		}
		response, err := server.App().Test(httptest.NewRequest(http.MethodGet, "/api/manga/cover?"+query.Encode(), nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			var payload map[string]any
			_ = json.NewDecoder(response.Body).Decode(&payload)
			t.Fatalf("cover status = %d, body=%v", response.StatusCode, payload)
		}
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	defaultCover := requestCover("", "")
	chapterTwoCover := requestCover("source-episode-2", domain.ChapterTitleKey("Chapter 2", "en"))
	if bytes.Equal(defaultCover, chapterTwoCover) {
		t.Fatal("chapter-specific thumbnail reused the title cover instead of Chapter 2's first page")
	}
}

func TestDownloadedAdPageInvalidatesCachedMangaCover(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := New(store, domain.NewLibrary(store, filepath.Join(root, "legacy.json")), domain.NewScanner(store, root, false, ".cbz"), t.TempDir(), databasePath, root)
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	cachePath, _ := server.mangaCoverCachePath(bookmark.Connector, bookmark.MangaID, "")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, []byte("stale ad cover"), 0o600); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, "chapter.cbz")
	writePresentationCoverCBZ(t, archivePath, testCoverPNG(t, 2, 2))
	server.invalidateMangaCoverAfterAdFilter(model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1", Title: "Chapter 1",
		Path: archivePath, PageCount: 1,
	}, 1)
	if _, err := os.Stat(cachePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cached cover stat error = %v; want invalidated cover removed", err)
	}
}

func TestMangaCoverBackfillUsesLocalArchiveAndPreservesReadProgress(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	downloadDir := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloadDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha Original Title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "ch1", "Chapter 1", "Chapter 1", 7); err != nil {
		t.Fatal(err)
	}
	page := testCoverPNG(t, 100, 1000)
	archivePath := filepath.Join(downloadDir, "Alpha", "Chapter 1.cbz")
	writePresentationCoverCBZ(t, archivePath, page)
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: domain.ChapterTitleKey("Chapter 1", "en"),
		Title: "Chapter 1", Path: archivePath, PageCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	server := New(store, domain.NewLibrary(store, filepath.Join(root, "legacy.json")), domain.NewScanner(store, downloadDir, false, ".cbz"), t.TempDir(), databasePath, downloadDir)
	app := server.App()

	startResponse, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/manga/covers/backfill", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer startResponse.Body.Close()
	if startResponse.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/manga/covers/backfill status = %d; want 202", startResponse.StatusCode)
	}
	deadline := time.Now().Add(2 * time.Second)
	var progress coverBackfillProgress
	for time.Now().Before(deadline) {
		response, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/manga/covers/backfill", nil))
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Backfill coverBackfillProgress `json:"backfill"`
		}
		if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
			_ = response.Body.Close()
			t.Fatal(err)
		}
		_ = response.Body.Close()
		progress = payload.Backfill
		if progress.State != "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if progress.State != "complete" || progress.Total != 1 || progress.Processed != 1 || progress.Cached != 1 {
		t.Fatalf("cover backfill progress = %+v; want one cached title", progress)
	}
	cachePath, _ := server.mangaCoverCachePath(bookmark.Connector, bookmark.MangaID, "")
	encoded, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(encoded))
	if err != nil || config.Width != 100 || config.Height != 150 {
		t.Fatalf("backfilled cover dimensions = %+v, %v; want a cropped 100x150 JPEG", config, err)
	}
	query := url.Values{"connector": {bookmark.Connector}, "mangaId": {bookmark.MangaID}}
	coverResponse, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/manga/cover?"+query.Encode(), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer coverResponse.Body.Close()
	if coverResponse.StatusCode != http.StatusOK || coverResponse.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("backfilled cover response = %d %q; want 200 image/jpeg", coverResponse.StatusCode, coverResponse.Header.Get("Content-Type"))
	}
	progressState, found, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !found || progressState.Page != 7 || progressState.Status != model.ReadingStatusStarted {
		t.Fatalf("reading progress after cover backfill = %+v, found=%v, err=%v", progressState, found, err)
	}
}

type coverBackfillFixtureFetcher struct {
	calls    []string
	images   map[string][]byte
	failures map[string]error
}

func (f *coverBackfillFixtureFetcher) FetchMangaCoverImage(_ context.Context, bookmark model.Bookmark, chapterID string) ([]byte, error) {
	if chapterID != "" {
		return nil, errors.New("backfill requested a chapter-specific cover")
	}
	f.calls = append(f.calls, bookmark.Connector)
	if err := f.failures[bookmark.Connector]; err != nil {
		return nil, err
	}
	return f.images[bookmark.Connector], nil
}

func TestMangaCoverBackfillTriesLinkedSourceAfterPrimaryFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	primary := model.Bookmark{
		Connector: "primary", MangaID: "primary-manga", Title: "Manga with linked source",
		Sources: []model.CanonicalTitleSource{
			{Connector: "primary", MangaID: "primary-manga", IsPrimary: true},
			{Connector: "alternate", MangaID: "alternate-manga"},
		},
	}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{primary}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, primary.Connector, primary.MangaID, "ch1", "Chapter 1", "Chapter 1", 7); err != nil {
		t.Fatal(err)
	}
	bookmarks := map[string]model.Bookmark{
		downloadUsageKey("primary", "primary-manga"):     primary,
		downloadUsageKey("alternate", "alternate-manga"): {Connector: "alternate", MangaID: "alternate-manga", Title: primary.Title},
	}
	fetcher := &coverBackfillFixtureFetcher{
		images:   map[string][]byte{"alternate": testCoverPNG(t, 100, 1000)},
		failures: map[string]error{"primary": errors.New("primary source is unavailable")},
	}
	server := New(store, domain.NewLibrary(store, filepath.Join(root, "legacy.json")), nil, t.TempDir(), databasePath, root)

	outcome, err := server.backfillOneCover(ctx, primary, bookmarks, fetcher)
	if err != nil || outcome != "cached" {
		t.Fatalf("backfillOneCover() = %q, %v; want cached cover from the linked source", outcome, err)
	}
	if len(fetcher.calls) != 2 || fetcher.calls[0] != "primary" || fetcher.calls[1] != "alternate" {
		t.Fatalf("cover source attempts = %v; want primary then alternate", fetcher.calls)
	}
	cachePath, _ := server.mangaCoverCachePath(primary.Connector, primary.MangaID, "")
	encoded, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(encoded))
	if err != nil || config.Width != 100 || config.Height != 150 {
		t.Fatalf("linked-source cached cover dimensions = %+v, %v; want 100x150 JPEG", config, err)
	}
	progress, found, err := store.GetReadingProgress(ctx, primary.Connector, primary.MangaID)
	if err != nil || !found || progress.Page != 7 || progress.Status != model.ReadingStatusStarted {
		t.Fatalf("reading progress after linked-source cover fetch = %+v, found=%v, err=%v", progress, found, err)
	}
}

func TestCoverCacheExpiresAndMissingSourcesAreRecognized(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cover.jpg")
	if err := os.WriteFile(path, []byte("cached"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if !coverCacheFresh(info, now) {
		t.Fatal("new cover cache should be fresh")
	}
	old := now.Add(-coverCacheTTL - time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if coverCacheFresh(info, now) {
		t.Fatal("expired cover cache should be refreshed")
	}
	for _, message := range []string{"no chapters are available for this title", "preview page returned HTTP 404", "title not found"} {
		if !coverSourceMissing(errors.New(message)) {
			t.Errorf("coverSourceMissing(%q) = false", message)
		}
	}
	if coverSourceMissing(errors.New("upstream connection timed out")) {
		t.Fatal("transient upstream error was classified as a missing title")
	}
}

func testCoverPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	source := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(source, source.Bounds(), &image.Uniform{C: color.RGBA{R: 80, G: 120, B: 180, A: 255}}, image.Point{}, draw.Src)
	var output bytes.Buffer
	if err := png.Encode(&output, source); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func writePresentationCoverCBZ(t *testing.T, path string, page []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	entry, err := archive.Create("0001.png")
	if err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if _, err := entry.Write(page); err != nil {
		_ = archive.Close()
		_ = file.Close()
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
