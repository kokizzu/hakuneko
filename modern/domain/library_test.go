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

func TestNormalizeChapterTitleIgnoresLanguageAndScanGroup(t *testing.T) {
	got := NormalizeChapterTitle("Vol.01 Ch.0001 - First chapter (en) [Group Name]")
	want := "vol 01 ch 0001 first chapter"
	if got != want {
		t.Fatalf("normalized title = %q, want %q", got, want)
	}
}
