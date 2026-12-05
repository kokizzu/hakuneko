package model

import (
	"context"
	"path/filepath"
	"testing"
)

func TestReplaceChapterCacheReplacesOnlyThatMangasSourceList(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[
		{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}},
		{"title":{"connector":"Fixture","manga":"Beta"},"key":{"connector":"fixture","manga":"beta"}}
	]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}

	alpha := []CachedChapter{{ID: "a1", Title: "Chapter 1", Language: "en"}, {ID: "a2", Title: "Chapter 2", Language: "id"}}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", alpha); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "beta", []CachedChapter{{ID: "b1", Title: "Chapter 1", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []CachedChapter{{ID: "a3", Title: "Chapter 3", Language: "en"}}); err != nil {
		t.Fatal(err)
	}

	gotAlpha, err := store.ListCachedChapters(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotAlpha) != 1 || gotAlpha[0].ID != "a3" {
		t.Fatalf("alpha cached chapters = %+v, want only replacement chapter a3", gotAlpha)
	}
	gotBeta, err := store.ListCachedChapters(ctx, "fixture", "beta")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotBeta) != 1 || gotBeta[0].ID != "b1" {
		t.Fatalf("beta cached chapters = %+v, want unchanged chapter b1", gotBeta)
	}
}
