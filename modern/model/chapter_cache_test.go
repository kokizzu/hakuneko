package model

import (
	"context"
	"database/sql"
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
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []CachedChapter{{ID: "a3", Title: "Chapter 3", Number: "3", Language: "en"}}); err != nil {
		t.Fatal(err)
	}

	gotAlpha, err := store.ListCachedChapters(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotAlpha) != 1 || gotAlpha[0].ID != "a3" || gotAlpha[0].Number != "3" {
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

func TestStoreMigrationPreservesChapterCacheAndAddsChapterNumber(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE bookmarks (
		connector TEXT NOT NULL,
		manga_id TEXT NOT NULL,
		connector_name TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL,
		imported_at INTEGER NOT NULL,
		PRIMARY KEY (connector,manga_id)
	)`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO bookmarks(connector,manga_id,connector_name,title,imported_at) VALUES('mangadot','73446','MangaDot','Fixture',1)`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE chapter_cache (
		connector TEXT NOT NULL,
		manga_id TEXT NOT NULL,
		chapter_id TEXT NOT NULL,
		title TEXT NOT NULL,
		language TEXT NOT NULL DEFAULT '',
		checked_at INTEGER NOT NULL,
		PRIMARY KEY (connector,manga_id,chapter_id,language),
		FOREIGN KEY (connector,manga_id) REFERENCES bookmarks(connector,manga_id) ON DELETE CASCADE
	)`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chapter_cache(connector,manga_id,chapter_id,title,language,checked_at) VALUES('mangadot','73446','source-4','7','en',1)`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	chapters, err := store.ListCachedChapters(context.Background(), "mangadot", "73446")
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "source-4" || chapters[0].Title != "7" || chapters[0].Number != "" || chapters[0].Language != "en" {
		t.Fatalf("migrated chapters = %+v; want existing cache preserved with empty new number", chapters)
	}
}
