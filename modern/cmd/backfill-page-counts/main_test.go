package main

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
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

func TestBackupDatabaseRefusesHomeTMPDIR(t *testing.T) {
	source := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := model.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", home)
	if _, err := backupDatabase(context.Background(), source); err == nil || !strings.Contains(err.Error(), "outside the home directory") {
		t.Fatalf("backupDatabase() error = %v; want home-directory TMPDIR refusal", err)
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

func TestInspectPageCountBackfillSeparatesImageArchivesFromInvalidArchives(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "fixture", MangaID: "manga-1", Title: "Fixture Manga"}}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	validPath := filepath.Join(root, "valid.cbz")
	writePageCountTestArchive(t, validPath)
	htmlPath := filepath.Join(root, "html.cbz")
	htmlFile, err := os.Create(htmlPath)
	if err != nil {
		t.Fatal(err)
	}
	htmlArchive := zip.NewWriter(htmlFile)
	htmlEntry, err := htmlArchive.Create("0001.ehtml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := htmlEntry.Write([]byte("<!doctype html><html><body>blocked</body></html>")); err != nil {
		t.Fatal(err)
	}
	if err := htmlArchive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := htmlFile.Close(); err != nil {
		t.Fatal(err)
	}
	invalidPath := filepath.Join(root, "invalid.cbz")
	if err := os.WriteFile(invalidPath, []byte("not a zip archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	for index, path := range []string{validPath, htmlPath, invalidPath} {
		if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
			Connector: "fixture", MangaID: "manga-1", TitleKey: string(rune('a' + index)), Title: "Chapter", Path: path,
		}); err != nil {
			t.Fatal(err)
		}
	}
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}

	report := inspectPageCountBackfill(files, domain.CountCBZPages)
	if report.PageCountsMissing != 3 || report.PageCountsRepairable != 1 || report.Failed != 2 || report.MissingFiles != 0 {
		t.Fatalf("audit report = %+v; want one repairable archive and two invalid archives", report)
	}
	if len(report.Errors) != 2 || report.TotalPages != 2 {
		t.Fatalf("audit errors/pages = %d / %d; want two archive diagnostics and two pages", len(report.Errors), report.TotalPages)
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
