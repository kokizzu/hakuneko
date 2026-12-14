package domain

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

type coverFixtureConnector struct {
	chapters []Chapter
	pageURL  string
	seen     string
}

func (*coverFixtureConnector) ID() string { return "fixture" }

func (c *coverFixtureConnector) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	return append([]Chapter(nil), c.chapters...), nil
}

func (c *coverFixtureConnector) ListPages(_ context.Context, _ *http.Client, chapter Chapter) ([]Page, error) {
	c.seen = chapter.ID
	return []Page{{URL: c.pageURL}}, nil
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
