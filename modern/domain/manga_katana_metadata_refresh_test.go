package domain

import (
	"context"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

type mangaKatanaMetadataFixture struct {
	tags []string
}

func (mangaKatanaMetadataFixture) ID() string { return "mangakatana" }

func (fixture mangaKatanaMetadataFixture) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	return []Chapter{{ID: "chapter-1", Title: "Chapter 1", Language: "en", MangaTitle: "A source title", MangaTags: fixture.tags}}, nil
}

func (mangaKatanaMetadataFixture) ListPages(context.Context, *http.Client, Chapter) ([]Page, error) {
	return nil, nil
}

func TestRefreshBookmarkTagsReplacesStaleTagsWithoutChangingTitleOrReadingProgress(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{
		Connector: "mangakatana", MangaID: "https://mangakatana.com/manga/alpha.1", Title: "My saved title",
		Tags: []string{"4 koma", "Action", "Adult", "Loli", "Shota", "Yuri"},
	}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one bookmark", added, err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "Chapter 1 lang en", "Chapter 1", 17); err != nil {
		t.Fatal(err)
	}

	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors[bookmark.Connector] = mangaKatanaMetadataFixture{tags: []string{"Action", "Romance"}}
	tags, err := scanner.RefreshBookmarkTags(ctx, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tags, []string{"Action", "Romance"}) {
		t.Fatalf("refreshed tags = %v, want source tags", tags)
	}

	updated, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != bookmark.Title {
		t.Fatalf("title changed to %q; want preserved title %q", updated.Title, bookmark.Title)
	}
	if !reflect.DeepEqual(updated.Tags, tags) {
		t.Fatalf("stored tags = %v, want %v", updated.Tags, tags)
	}
	progress, found, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !found {
		t.Fatalf("GetReadingProgress() = found %v, err %v", found, err)
	}
	if progress.ChapterTitle != "Chapter 1" || progress.Page != 17 {
		t.Fatalf("reading progress changed: %+v", progress)
	}
}
