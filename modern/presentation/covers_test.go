package presentation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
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
	if cacheControl := response.Header.Get("Cache-Control"); cacheControl != "private, max-age=86400" {
		t.Fatalf("cover cache-control = %q; want a one-day private browser cache matching cover.jpg", cacheControl)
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
