package model

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAddBookmarksInsertsOnceAndKeepsExistingEntries(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	bookmarks := []Bookmark{
		{Connector: " MangaDex ", ConnectorName: "MangaDex", MangaID: "https://mangadex.org/title/one", Title: "One"},
		{Connector: "mangadex", ConnectorName: "MangaDex", MangaID: "https://mangadex.org/title/one", Title: "One duplicate"},
		{Connector: "asurascans", ConnectorName: "Asura Scans", MangaID: "https://asuracomic.net/series/two", Title: "Two"},
	}
	added, err := store.AddBookmarks(ctx, bookmarks)
	if err != nil {
		t.Fatal(err)
	}
	if added != 2 {
		t.Fatalf("added %d bookmarks, want 2", added)
	}
	added, err = store.AddBookmarks(ctx, bookmarks)
	if err != nil {
		t.Fatal(err)
	}
	if added != 0 {
		t.Fatalf("duplicate import added %d bookmarks, want 0", added)
	}
	rows, total, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("bookmarks total=%d rows=%d, want 2", total, len(rows))
	}
	var found bool
	for _, row := range rows {
		if row.Connector == "mangadex" && row.Title == "One" {
			found = true
		}
	}
	if !found {
		t.Fatalf("existing bookmark was overwritten: %+v", rows)
	}
}

func TestAddBookmarksValidatesAllRowsBeforeWriting(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	added, err := store.AddBookmarks(ctx, []Bookmark{
		{Connector: "mangadex", MangaID: "one", Title: "One"},
		{Connector: "", MangaID: "two", Title: "Two"},
	})
	if err == nil || added != 0 {
		t.Fatalf("AddBookmarks() = %d, %v; want validation error and no inserts", added, err)
	}
	_, total, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Fatalf("partial import wrote %d rows", total)
	}
}
