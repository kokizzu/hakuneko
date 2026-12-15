package domain

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestExistingChapterBaselinePreventsDuplicateQueue(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_, _, err = store.ImportLegacy(ctx, "legacy.json", []byte(`[{"title":{"connector":"MangaHere","manga":"Alpha"},"key":{"connector":"mangahere","manga":"/alpha/"}}]`))
	if err != nil {
		t.Fatal(err)
	}

	downloadDir := t.TempDir()
	chapterPath := filepath.Join(downloadDir, "MangaHere", "Alpha", "Vol.01 Ch.0001 - First chapter.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("existing archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	lib := NewLibrary(store, "legacy.json")
	report, err := lib.ImportExistingDownloads(ctx, downloadDir, true, ".cbz")
	if err != nil {
		t.Fatal(err)
	}
	if report.Files != 1 || report.Rows != 1 {
		t.Fatalf("baseline report = %+v, want one indexed chapter", report)
	}

	key := ChapterTitleKey("Vol.01 Ch.0001 - First chapter (en) [Scan Group]", "en")
	found, err := store.HasDownloadedChapter(ctx, "mangahere", "/alpha/", key)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("existing chapter was not recognized")
	}
	if err := os.Remove(chapterPath); err != nil {
		t.Fatal(err)
	}
	found, err = store.HasDownloadedChapter(ctx, "mangahere", "/alpha/", key)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("deleted chapter file was still treated as downloaded")
	}
}

func TestExistingDownloadsImporterUnderstandsCanonicalTitleLayoutAndPrefersIt(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", ConnectorName: "Fixture", MangaID: "series-1", Title: "Title Oriented Series"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	canonical, err := store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	downloadRoot := filepath.Join(root, "downloads")
	canonicalPath := filepath.Join(CanonicalTitleSourceDirectory(downloadRoot, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, "en"), "Chapter 2.cbz")
	legacyPath := filepath.Join(downloadRoot, bookmark.Title, "Chapter 2.cbz")
	for _, path := range []string{canonicalPath, legacyPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := NewLibrary(store, "legacy.json").ImportExistingDownloads(ctx, downloadRoot, false, ".cbz")
	if err != nil {
		t.Fatal(err)
	}
	if report.Files != 1 || report.Rows != 1 {
		t.Fatalf("import report = %+v; want one unique source chapter", report)
	}
	key := ChapterTitleKey("Chapter 2", "en")
	downloaded, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, key)
	if err != nil {
		t.Fatal(err)
	}
	if downloaded.Path != canonicalPath {
		t.Fatalf("indexed path = %q; want canonical title path %q", downloaded.Path, canonicalPath)
	}
}

func TestNormalizeChapterTitleIgnoresLanguageAndScanGroup(t *testing.T) {
	got := NormalizeChapterTitle("Vol.01 Ch.0001 - First chapter (en) [Group Name]")
	want := "vol 01 ch 0001 first chapter"
	if got != want {
		t.Fatalf("normalized title = %q, want %q", got, want)
	}
}
