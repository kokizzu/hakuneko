package model

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSourceCatalogSyncReplacesQueryCacheAndPersistsEmptyResults(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	first := []CachedManga{
		{ID: "one", Title: "Alpha", URL: "https://mangadex.org/title/one"},
		{ID: "two", Title: "Beta", URL: "https://mangadex.org/title/two"},
	}
	if err := store.ReplaceSourceCatalog(ctx, "MangaDex", " Alpha   Story ", first); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceSourceCatalog(ctx, "mangadex", "alpha story", []CachedManga{{ID: "two", Title: "Beta revised", URL: "https://mangadex.org/title/two"}}); err != nil {
		t.Fatal(err)
	}
	items, total, syncedAt, err := store.ListSourceCatalog(ctx, "mangadex", "ALPHA story", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != "two" || items[0].Title != "Beta revised" || syncedAt.IsZero() {
		t.Fatalf("source catalog = %+v, total=%d, syncedAt=%v", items, total, syncedAt)
	}
	if err := store.ReplaceSourceCatalog(ctx, "mangadex", "alpha story", nil); err != nil {
		t.Fatal(err)
	}
	items, total, syncedAt, err = store.ListSourceCatalog(ctx, "mangadex", "alpha story", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(items) != 0 || syncedAt.IsZero() {
		t.Fatalf("empty sync cache = %+v, total=%d, syncedAt=%v", items, total, syncedAt)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, total, syncedAt, err = store.ListSourceCatalog(ctx, "mangadex", "alpha story", 10, 0)
	if err != nil || total != 0 || syncedAt.IsZero() {
		t.Fatalf("reopened source catalog total=%d syncedAt=%v err=%v", total, syncedAt, err)
	}
}

func TestSourceCatalogRejectsIncompleteItemsWithoutReplacingCache(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.ReplaceSourceCatalog(ctx, "mangadex", "alpha", []CachedManga{{ID: "one", Title: "Alpha", URL: "https://mangadex.org/title/one"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceSourceCatalog(ctx, "mangadex", "alpha", []CachedManga{{ID: "two", Title: "", URL: "https://mangadex.org/title/two"}}); err == nil {
		t.Fatal("ReplaceSourceCatalog should reject incomplete records")
	}
	items, total, _, err := store.ListSourceCatalog(ctx, "mangadex", "alpha", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || items[0].ID != "one" {
		t.Fatalf("invalid replacement destroyed prior cache: %+v", items)
	}
}
