package presentation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRefreshDownloadUsageAggregatesPageCounts(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	for _, chapter := range []struct {
		key      string
		pages    int
		contents string
	}{{key: "chapter-1", pages: 3, contents: "first"}, {key: "chapter-2", contents: "second"}} {
		chapterPath := filepath.Join(root, chapter.key+".cbz")
		if err := os.WriteFile(chapterPath, []byte(chapter.contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID,
			TitleKey: chapter.key, Title: chapter.key, Path: chapterPath, PageCount: chapter.pages,
		}); err != nil {
			t.Fatal(err)
		}
	}

	server := &Server{store: store, downloadDir: root}
	server.refreshDownloadUsage()
	usage := server.diskUsage.byTitle[downloadUsageKey(bookmark.Connector, bookmark.MangaID)]
	if usage.Chapters != 2 || usage.Pages != 3 || usage.PageCountedChapters != 1 {
		t.Fatalf("downloaded usage = %+v; want two chapters, three pages, one counted chapter", usage)
	}
}

func TestDownloadUsageReturnsCachedSnapshotWhileRefreshIsInFlight(t *testing.T) {
	server := &Server{}
	cachedUsage := model.DownloadedUsage{Bytes: 512, Chapters: 2}
	server.diskUsage.loaded = true
	server.diskUsage.loadedAt = time.Now().Add(-time.Hour)
	server.diskUsage.refreshing = true
	server.diskUsage.report = diskUsageReport{DownloadedBytes: 512}
	server.diskUsage.byTitle = map[string]model.DownloadedUsage{
		downloadUsageKey("fixture", "title"): cachedUsage,
	}

	startedAt := time.Now()
	report, byTitle, err := server.downloadUsage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(startedAt); elapsed > 100*time.Millisecond {
		t.Fatalf("downloadUsage blocked for %s while refresh was in flight", elapsed)
	}
	if !report.Refreshing {
		t.Fatal("refreshing state is not exposed while a refresh is in flight")
	}
	if report.DownloadedBytes != 512 || byTitle[downloadUsageKey("fixture", "title")] != cachedUsage {
		t.Fatalf("stale cached usage was not returned: report=%+v byTitle=%+v", report, byTitle)
	}
}

func TestSummarizeDownloadedUsageByConnector(t *testing.T) {
	usage := summarizeConnectorStorage(map[string]model.DownloadedUsage{
		downloadUsageKey("alpha", "manga-1"): {Bytes: 9, Chapters: 2},
		downloadUsageKey("alpha", "manga-2"): {Bytes: 4, Chapters: 1},
		downloadUsageKey("beta", "manga-3"):  {Bytes: 7, Chapters: 1},
	})
	if len(usage) != 2 {
		t.Fatalf("connector storage entries = %+v, want two connectors", usage)
	}
	if usage[0].Connector != "alpha" || usage[0].Titles != 2 || usage[0].Chapters != 3 || usage[0].Bytes != 13 {
		t.Fatalf("largest connector storage = %+v, want alpha: 2 titles, 3 chapters, 13 bytes", usage[0])
	}
	if usage[1].Connector != "beta" || usage[1].Titles != 1 || usage[1].Chapters != 1 || usage[1].Bytes != 7 {
		t.Fatalf("second connector storage = %+v, want beta: 1 title, 1 chapter, 7 bytes", usage[1])
	}
}

func TestStatFilesystemForPathUsesNearestExistingParent(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "not-created", "manga")

	filesystem, measuredPath, fallback, err := statFilesystemForPath(missing)
	if err != nil {
		t.Fatal(err)
	}
	if !fallback || measuredPath != root {
		t.Fatalf("statFilesystemForPath() path=%q fallback=%v; want nearest existing parent %q", measuredPath, fallback, root)
	}
	if filesystem.Blocks == 0 || filesystem.Bsize == 0 {
		t.Fatalf("filesystem details are empty: %+v", filesystem)
	}
}

func TestStatFilesystemForPathRejectsEmptyPath(t *testing.T) {
	if _, _, _, err := statFilesystemForPath(""); err == nil {
		t.Fatal("empty download path unexpectedly returned filesystem data")
	}
}
