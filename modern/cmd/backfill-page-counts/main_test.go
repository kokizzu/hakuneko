package main

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestApplyPageCountBackfillStoresImagePageCount(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "fixture", MangaID: "manga-1", Title: "Fixture Manga"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "chapter.cbz")
	writePageCountTestArchive(t, path)
	item := model.ExistingChapter{Connector: "fixture", MangaID: "manga-1", TitleKey: "chapter 1", Title: "Chapter 1", Path: path}
	if err := store.RecordDownloadedChapter(ctx, item); err != nil {
		t.Fatal(err)
	}
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}

	report := applyPageCountBackfill(ctx, store, files, domain.CountCBZPages)
	if report.PageCountsMissing != 1 || report.Updated != 1 || report.Failed != 0 || report.MissingFiles != 0 {
		t.Fatalf("backfill report = %+v; want one updated chapter", report)
	}
	chapter, err := store.GetDownloadedChapter(ctx, item.Connector, item.MangaID, item.TitleKey)
	if err != nil {
		t.Fatal(err)
	}
	if chapter.PageCount != 2 {
		t.Fatalf("stored page count = %d; want 2", chapter.PageCount)
	}
}

func TestApplyPageCountBackfillReportsMissingArchive(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "fixture", MangaID: "manga-1", Title: "Fixture Manga"}}); err != nil {
		t.Fatal(err)
	}
	item := model.ExistingChapter{Connector: "fixture", MangaID: "manga-1", TitleKey: "chapter 1", Title: "Chapter 1", Path: filepath.Join(t.TempDir(), "missing.cbz")}
	if err := store.RecordDownloadedChapter(ctx, item); err != nil {
		t.Fatal(err)
	}
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	report := applyPageCountBackfill(ctx, store, files, domain.CountCBZPages)
	if report.PageCountsMissing != 1 || report.MissingFiles != 1 || report.Failed != 0 || len(report.Errors) != 1 {
		t.Fatalf("backfill report = %+v; want one missing-file diagnostic", report)
	}
}

func writePageCountTestArchive(t *testing.T, path string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for _, name := range []string{"001.jpg", "002.png", "notes.txt"} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("page")); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
