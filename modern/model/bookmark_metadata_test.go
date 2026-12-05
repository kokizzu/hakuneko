package model

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBookmarkTagsPersistAndCanBeSearched(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/123/", Title: "nHentai gallery 123"}
	if added, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one insert", added, err)
	}
	wantTags := []string{"Action", "Fantasy"}
	if err := store.UpdateBookmarkMetadata(ctx, bookmark.Connector, bookmark.MangaID, "Proper Gallery Title", []string{"Fantasy", "Action", " fantasy "}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Proper Gallery Title" || !reflect.DeepEqual(got.Tags, wantTags) {
		t.Fatalf("bookmark metadata = title %q tags %v; want title %q tags %v", got.Title, got.Tags, "Proper Gallery Title", wantTags)
	}
	results, total, err := store.ListBookmarks(ctx, "fantasy", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(results) != 1 || results[0].MangaID != bookmark.MangaID {
		t.Fatalf("tag search = total %d, rows %+v; want the bookmark", total, results)
	}
}
