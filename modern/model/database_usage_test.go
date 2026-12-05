package model

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDatabaseUsageReportsPhysicalAndPerTableMetrics(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", []byte(`[{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "alpha", "ch-1", "Chapter 1", "en", "queued", "", ""); err != nil {
		t.Fatal(err)
	}

	usage, err := store.DatabaseUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if usage.DatabaseBytes <= 0 || usage.TotalBytes < usage.DatabaseBytes || usage.PageSize <= 0 || usage.PageCount <= 0 {
		t.Fatalf("database metrics = %+v, want physical size and SQLite pages", usage)
	}
	var bookmarks, chapters *DatabaseTableUsage
	for index := range usage.Tables {
		switch usage.Tables[index].Name {
		case "bookmarks":
			bookmarks = &usage.Tables[index]
		case "chapters":
			chapters = &usage.Tables[index]
		}
	}
	if bookmarks == nil || bookmarks.Rows != 1 || bookmarks.SizeBytes <= 0 {
		t.Fatalf("bookmark table metrics = %+v, want one row and allocated bytes", bookmarks)
	}
	if chapters == nil || chapters.Rows != 1 || chapters.SizeBytes <= 0 {
		t.Fatalf("chapter table metrics = %+v, want one row and allocated bytes", chapters)
	}
}
