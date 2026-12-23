package domain

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

type coverFixtureConnector struct {
	chapters  []Chapter
	pages     []Page
	pageURL   string
	seen      string
	listCalls int
	pageCalls int
}

func (*coverFixtureConnector) ID() string { return "fixture" }

func (c *coverFixtureConnector) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	c.listCalls++
	return append([]Chapter(nil), c.chapters...), nil
}

func (c *coverFixtureConnector) ListPages(_ context.Context, _ *http.Client, chapter Chapter) ([]Page, error) {
	c.pageCalls++
	c.seen = chapter.ID
	if len(c.pages) > 0 {
		return append([]Page(nil), c.pages...), nil
	}
	return []Page{{URL: c.pageURL}}, nil
}

func TestFetchMangaCoverImageSkipsConfirmedAdvertisementPage(t *testing.T) {
	adImage := encodePNG(t, advertisementFixture(1000, 563))
	comicImage := []byte("ordinary first comic page")
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Path == "/ad.png" {
			_, _ = w.Write(adImage)
			return
		}
		_, _ = w.Write(comicImage)
	}))
	defer imageServer.Close()

	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha Original Title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	signature, err := ComputeImageSignature(adImage)
	if err != nil {
		t.Fatal(err)
	}
	signature.Classification = "confirmed-ad"
	if err := store.SaveAdImageSignature(ctx, signature); err != nil {
		t.Fatal(err)
	}
	connector := &coverFixtureConnector{
		chapters: []Chapter{{ID: "ch1", Title: "Chapter 1", Language: "en"}},
		pages:    []Page{{URL: imageServer.URL + "/ad.png"}, {URL: imageServer.URL + "/comic.png"}},
	}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors["fixture"] = connector

	cover, err := scanner.FetchMangaCoverImage(ctx, bookmark, "")
	if err != nil {
		t.Fatalf("FetchMangaCoverImage() error = %v", err)
	}
	if !bytes.Equal(cover, comicImage) {
		t.Fatalf("cover size = %d bytes; want the first non-ad image size %d bytes", len(cover), len(comicImage))
	}
}

func TestFetchMangaCoverImageUsesFirstNaturalChapterWithoutChangingBookmark(t *testing.T) {
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	}))
	defer imageServer.Close()

	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha Original Title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "ch10", "chapter 10", "Chapter 10", 7); err != nil {
		t.Fatal(err)
	}
	connector := &coverFixtureConnector{chapters: []Chapter{
		{ID: "ch10", Title: "Chapter 10", Language: "en"},
		{ID: "ch2", Title: "Chapter 2", Language: "en"},
	}, pageURL: imageServer.URL}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors["fixture"] = connector

	data, err := scanner.FetchMangaCoverImage(ctx, bookmark, "")
	if err != nil {
		t.Fatalf("FetchMangaCoverImage() error = %v", err)
	}
	if connector.seen != "ch2" {
		t.Fatalf("cover chapter = %q; want natural first chapter ch2", connector.seen)
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || decoded.Bounds().Dx() != 2 || decoded.Bounds().Dy() != 2 {
		t.Fatalf("decoded cover bounds = %v, %v; want the 2x2 fixture image", decoded, err)
	}
	gotBookmark, err := store.GetBookmark(ctx, "fixture", "alpha")
	if err != nil || gotBookmark.Title != "Alpha Original Title" {
		t.Fatalf("bookmark after cover fetch = %q, %v", gotBookmark.Title, err)
	}
	progress, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
	if err != nil || !found || progress.Page != 7 || progress.ChapterID != "ch10" {
		t.Fatalf("reading progress after cover fetch = %+v, found=%v, err=%v", progress, found, err)
	}
}

func TestFetchMangaCoverImageIgnoresStaleCachedChaptersWhenLiveTitleIsMissing(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha Original Title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []model.CachedChapter{{ID: "old-chapter", Title: "Chapter 1", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	connector := &coverFixtureConnector{}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors["fixture"] = connector

	_, err = scanner.FetchMangaCoverImage(ctx, bookmark, "")
	if err == nil || err.Error() != "no chapters are available for this title" {
		t.Fatalf("FetchMangaCoverImage() error = %v; want live missing-title result", err)
	}
	if connector.seen != "" {
		t.Fatalf("cover fetch used stale cached chapter %q after live title disappeared", connector.seen)
	}
}

func TestFetchMangaCoverImageUsesDownloadedFirstChapterWithoutNetwork(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloadDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha Original Title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []model.CachedChapter{{ID: "ch1", Title: "Chapter 1", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	page := coverFixturePNG(t)
	archivePath := filepath.Join(downloadDir, "Alpha", "Chapter 1.cbz")
	// Empty image entries must not block the usable page that follows them.
	writeCoverCBZ(t, archivePath, []byte{}, page)
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: ChapterTitleKey("Chapter 1", "en"),
		Title: "Chapter 1", Path: archivePath, PageCount: 2,
	}); err != nil {
		t.Fatal(err)
	}
	connector := &coverFixtureConnector{chapters: []Chapter{{ID: "ch1", Title: "Chapter 1", Language: "en"}}}
	scanner := NewScanner(store, downloadDir, false, ".cbz")
	scanner.connectors["fixture"] = connector

	data, err := scanner.FetchMangaCoverImage(ctx, bookmark, "")
	if err != nil {
		t.Fatalf("FetchMangaCoverImage() error = %v", err)
	}
	if !bytes.Equal(data, page) {
		t.Fatal("cover bytes did not come from the downloaded Chapter 1 archive")
	}
	if connector.listCalls != 0 || connector.pageCalls != 0 {
		t.Fatalf("cover used upstream calls: ListChapters=%d ListPages=%d", connector.listCalls, connector.pageCalls)
	}
}

func TestFetchMangaChapterCoverImageUsesTitleKeyForDownloadedChapter(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha Original Title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	chapterOnePath := filepath.Join(downloadDir, "Alpha", "Chapter 1.cbz")
	chapterTwoPath := filepath.Join(downloadDir, "Alpha", "Chapter 2.cbz")
	chapterOnePage := []byte("chapter one first page")
	chapterTwoPage := []byte("chapter two first page")
	writeCoverCBZ(t, chapterOnePath, chapterOnePage)
	writeCoverCBZ(t, chapterTwoPath, chapterTwoPage)
	for _, item := range []model.ExistingChapter{
		{Connector: "fixture", MangaID: "alpha", TitleKey: ChapterTitleKey("Chapter 1", "en"), Title: "Chapter 1", Path: chapterOnePath, PageCount: 1},
		{Connector: "fixture", MangaID: "alpha", TitleKey: ChapterTitleKey("Chapter 2", "en"), Title: "Chapter 2", Path: chapterTwoPath, PageCount: 1},
	} {
		if err := store.RecordDownloadedChapter(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	scanner := NewScanner(store, downloadDir, false, ".cbz")

	for _, chapterID := range []string{"", "source-episode-2"} {
		data, err := scanner.FetchMangaChapterCoverImage(ctx, bookmark, chapterID, ChapterTitleKey("Chapter 2", "en"))
		if err != nil {
			t.Fatalf("FetchMangaChapterCoverImage(chapterID=%q) error = %v", chapterID, err)
		}
		if !bytes.Equal(data, chapterTwoPage) {
			t.Fatalf("chapter thumbnail with source ID %q = %q; want first page from Chapter 2", chapterID, data)
		}
	}
}

func TestFetchMangaCoverImageFallsBackToDownloadedChapterWhenFirstChapterHasNoPages(t *testing.T) {
	pageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "chapter page unavailable", http.StatusBadGateway)
	}))
	defer pageServer.Close()
	ctx := context.Background()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloadDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha Original Title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []model.CachedChapter{
		{ID: "ch1", Title: "Chapter 1", Language: "en"},
		{ID: "ch2", Title: "Chapter 2", Language: "en"},
	}); err != nil {
		t.Fatal(err)
	}
	page := coverFixturePNG(t)
	archivePath := filepath.Join(downloadDir, "Alpha", "Chapter 2.cbz")
	writeCoverCBZ(t, archivePath, page)
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: ChapterTitleKey("Chapter 2", "en"),
		Title: "Chapter 2", Path: archivePath, PageCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	connector := &coverFixtureConnector{
		chapters: []Chapter{{ID: "ch1", Title: "Chapter 1", Language: "en"}},
		pageURL:  pageServer.URL,
	}
	scanner := NewScanner(store, downloadDir, false, ".cbz")
	scanner.connectors["fixture"] = connector

	data, err := scanner.FetchMangaCoverImage(ctx, bookmark, "")
	if err != nil {
		t.Fatalf("FetchMangaCoverImage() error = %v", err)
	}
	if !bytes.Equal(data, page) {
		t.Fatal("cover bytes did not fall back to the downloaded Chapter 2 archive")
	}
	if connector.seen != "ch1" || connector.pageCalls != 1 {
		t.Fatalf("cover upstream probe = chapter %q, calls=%d; want first chapter once before local fallback", connector.seen, connector.pageCalls)
	}
}

func coverFixturePNG(t *testing.T) []byte {
	t.Helper()
	var output bytes.Buffer
	if err := png.Encode(&output, image.NewRGBA(image.Rect(0, 0, 12, 18))); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func writeCoverCBZ(t *testing.T, path string, pages ...[]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for index, page := range pages {
		entry, err := archive.Create(fmt.Sprintf("%04d.png", index+1))
		if err != nil {
			_ = archive.Close()
			_ = file.Close()
			t.Fatal(err)
		}
		if _, err := entry.Write(page); err != nil {
			_ = archive.Close()
			_ = file.Close()
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
