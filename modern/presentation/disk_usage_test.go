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
	if err := store.UpdateDownloadedChapterFileSizes(ctx, []model.DownloadedChapterFileSize{
		{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-1"},
		{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-2"},
	}); err != nil {
		t.Fatal(err)
	}

	server := &Server{store: store, downloadDir: root}
	server.refreshDownloadUsage()
	usage := server.diskUsage.byTitle[downloadUsageKey(bookmark.Connector, bookmark.MangaID)]
	if usage.Chapters != 2 || usage.Pages != 3 || usage.PageCountedChapters != 1 {
		t.Fatalf("downloaded usage = %+v; want two chapters, three pages, one counted chapter", usage)
	}
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cachedFiles := 0
	for _, file := range files {
		if file.FileSizeBytes > 0 {
			cachedFiles++
		}
	}
	if cachedFiles != 2 {
		t.Fatalf("reconciled archive sizes cached in SQLite = %d; want both archives", cachedFiles)
	}
}

func TestCompletedDownloadUpdatesCachedUsageImmediately(t *testing.T) {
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
	firstPath := filepath.Join(root, "chapter-1.cbz")
	if err := os.WriteFile(firstPath, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := model.ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: firstPath, PageCount: 2}
	if err := store.RecordDownloadedChapter(ctx, first); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, downloadDir: root}
	server.refreshDownloadUsage()
	secondPath := filepath.Join(root, "chapter-2.cbz")
	if err := os.WriteFile(secondPath, []byte("second archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := model.ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 2 lang en", Title: "Chapter 2", Path: secondPath, PageCount: 3}
	if err := store.RecordDownloadedChapter(ctx, second); err != nil {
		t.Fatal(err)
	}
	server.updateDownloadedChapterUsage(second)
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.TitleKey == second.TitleKey && file.FileSizeBytes != int64(len("second archive")) {
			t.Fatalf("persisted size for completed chapter = %d; want %d", file.FileSizeBytes, len("second archive"))
		}
	}
	usage := server.diskUsage.byTitle[downloadUsageKey("fixture", "alpha")]
	if usage.Chapters != 2 || usage.Pages != 5 || usage.Bytes != int64(len("first")+len("second archive")) {
		t.Fatalf("incrementally updated chapter usage = %+v; want both chapters, pages, and byte sizes", usage)
	}
	if server.diskUsage.report.DownloadedBytes != int64(len("first")+len("second archive")) {
		t.Fatalf("incremental total downloaded bytes = %d; want both files", server.diskUsage.report.DownloadedBytes)
	}
	if time.Since(server.diskUsage.loadedAt) > time.Second || server.diskUsage.report.Refreshing {
		t.Fatalf("download completion did not refresh the in-memory snapshot: loadedAt=%s report=%+v", server.diskUsage.loadedAt, server.diskUsage.report)
	}
}

func TestCompletedDownloadDuringInitialRefreshDoesNotInvalidateRefresh(t *testing.T) {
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
	archivePath := filepath.Join(root, "chapter.cbz")
	if err := os.WriteFile(archivePath, []byte("new chapter"), 0o600); err != nil {
		t.Fatal(err)
	}
	chapter := model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID,
		TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: archivePath, PageCount: 4,
	}
	if err := store.RecordDownloadedChapter(ctx, chapter); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, downloadDir: root}
	server.diskUsage.refreshing = true
	server.diskUsage.revision = 7

	server.updateDownloadedChapterUsage(chapter)

	if server.diskUsage.revision != 7 {
		t.Fatalf("completed download changed refresh revision to %d; want 7", server.diskUsage.revision)
	}
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].FileSizeBytes != int64(len("new chapter")) {
		t.Fatalf("persisted downloaded files = %+v; want the new chapter's file size", files)
	}
	key := downloadedChapterKey{chapter.Connector, chapter.MangaID, chapter.TitleKey}
	pending := server.diskUsage.pendingFiles[key]
	if pending.FileSizeBytes != int64(len("new chapter")) {
		t.Fatalf("pending chapter file = %+v; want it retained for the in-flight refresh", pending)
	}
	snapshot := make(map[downloadedChapterKey]model.DownloadedChapterFile)
	mergePendingDownloadedChapterFiles(snapshot, server.diskUsage.pendingFiles)
	usage, _, _ := aggregateDownloadedUsage(snapshot, diskUsageReport{})
	if usage.DownloadedBytes != int64(len("new chapter")) {
		t.Fatalf("refreshed total after merging concurrent completion = %d; want %d", usage.DownloadedBytes, len("new chapter"))
	}
	server.diskUsage.loaded = true
	server.diskUsage.pendingFiles = nil
	server.diskUsage.chapterFiles = make(map[downloadedChapterKey]model.DownloadedChapterFile)
	server.diskUsage.report = diskUsageReport{}
	server.updateDownloadedChapterUsage(chapter)
	titleUsage := server.diskUsage.byTitle[downloadUsageKey(bookmark.Connector, bookmark.MangaID)]
	if titleUsage.Chapters != 1 || titleUsage.Pages != 4 || titleUsage.Bytes != int64(len("new chapter")) || !server.diskUsage.report.Refreshing {
		t.Fatalf("completion during stale refresh did not update cached snapshot: usage=%+v report=%+v", titleUsage, server.diskUsage.report)
	}
}

func TestInitialDownloadUsageUsesPersistedArchiveSizes(t *testing.T) {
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
	archivePath := filepath.Join(root, "chapter.cbz")
	if err := os.WriteFile(archivePath, []byte("persisted size"), 0o600); err != nil {
		t.Fatal(err)
	}
	item := model.ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: archivePath, PageCount: 1}
	if err := store.RecordDownloadedChapter(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, []byte("a larger file that must not be restatted on every request"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, downloadDir: root}
	loaded, err := server.loadCachedDownloadUsage(ctx)
	if err != nil || !loaded {
		t.Fatalf("loadCachedDownloadUsage() = %v, %v; want loaded cached data", loaded, err)
	}
	usage := server.diskUsage.byTitle[downloadUsageKey("fixture", "alpha")]
	wantBytes := int64(len("persisted size"))
	if usage.Bytes != wantBytes || server.diskUsage.report.DownloadedBytes != wantBytes {
		t.Fatalf("initial download usage = title %d bytes, total %d; want cached %d bytes", usage.Bytes, server.diskUsage.report.DownloadedBytes, wantBytes)
	}
}

func TestRefreshDownloadUsageUsesPersistedPositiveArchiveSizes(t *testing.T) {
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
	archivePath := filepath.Join(root, "chapter.cbz")
	if err := os.WriteFile(archivePath, []byte("the archive's current size is not remeasured"), 0o600); err != nil {
		t.Fatal(err)
	}
	chapter := model.ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: archivePath, PageCount: 1}
	if err := store.RecordDownloadedChapter(ctx, chapter); err != nil {
		t.Fatal(err)
	}
	const cachedBytes = int64(123)
	if err := store.UpdateDownloadedChapterFileSizes(ctx, []model.DownloadedChapterFileSize{{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: chapter.TitleKey, Bytes: cachedBytes,
	}}); err != nil {
		t.Fatal(err)
	}

	server := &Server{store: store, downloadDir: root}
	server.refreshDownloadUsage()
	usage := server.diskUsage.byTitle[downloadUsageKey(bookmark.Connector, bookmark.MangaID)]
	if usage.Bytes != cachedBytes || server.diskUsage.report.DownloadedBytes != cachedBytes {
		t.Fatalf("refresh remeasured cached archive size: title=%d total=%d; want persisted %d", usage.Bytes, server.diskUsage.report.DownloadedBytes, cachedBytes)
	}
}

func TestRefreshDownloadUsageCountsSharedArchiveForEachTitle(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []model.Bookmark{
		{Connector: "nhentai", MangaID: "https://nhentai.net/g/113000/", Title: "Same gallery title"},
		{Connector: "nhentai", MangaID: "https://nhentai.net/g/571462/", Title: "Same gallery title"},
	}
	if _, err := store.AddBookmarks(ctx, bookmarks); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, "Same gallery title", "Oneshot.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, []byte("shared archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bookmark := range bookmarks {
		if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID,
			TitleKey: "oneshot lang en", Title: "Oneshot", Path: archivePath, PageCount: 3,
		}); err != nil {
			t.Fatal(err)
		}
	}

	server := &Server{store: store, downloadDir: root}
	server.refreshDownloadUsage()
	for _, bookmark := range bookmarks {
		usage := server.diskUsage.byTitle[downloadUsageKey(bookmark.Connector, bookmark.MangaID)]
		if usage.Chapters != 1 || usage.Pages != 3 || usage.Bytes != int64(len("shared archive")) {
			t.Errorf("downloaded usage for %s = %+v; want its shared archive counted", bookmark.MangaID, usage)
		}
	}
	if got := server.diskUsage.report.DownloadedBytes; got != int64(len("shared archive")) {
		t.Errorf("physical library bytes = %d; want shared archive counted once", got)
	}
	if got := server.diskUsage.report.ByConnector; len(got) != 1 || got[0].Titles != 2 || got[0].Chapters != 2 || got[0].Bytes != int64(len("shared archive")) {
		t.Errorf("connector storage = %+v; want 2 title records, 2 chapters, and unique physical bytes", got)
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

func TestDownloadUsageRefreshesAfterExternalArchiveImport(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	externalStore, err := model.OpenExisting(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = externalStore.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "external-import", Title: "External Import"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	writeArchive := func(name string) string {
		t.Helper()
		path := filepath.Join(root, name+".cbz")
		if err := os.WriteFile(path, []byte(name+" archive"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: writeArchive("chapter-1"), PageCount: 4,
	}); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, downloadDir: root}
	server.refreshDownloadUsage()
	key := downloadUsageKey(bookmark.Connector, bookmark.MangaID)
	if got := server.diskUsage.byTitle[key].Chapters; got != 1 {
		t.Fatalf("initial cached chapter count = %d; want 1", got)
	}
	if err := externalStore.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: "chapter 2 lang en", Title: "Chapter 2", Path: writeArchive("chapter-2"), PageCount: 5,
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, usage, err := server.downloadUsage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if usage[key].Chapters == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("external archive import did not refresh cached usage; got %+v", server.diskUsage.byTitle[key])
}

func TestSummarizeDownloadedUsageByConnector(t *testing.T) {
	usage := summarizeConnectorStorage(map[string]model.DownloadedUsage{
		downloadUsageKey("alpha", "manga-1"): {Bytes: 9, Chapters: 2},
		downloadUsageKey("alpha", "manga-2"): {Bytes: 4, Chapters: 1},
		downloadUsageKey("beta", "manga-3"):  {Bytes: 7, Chapters: 1},
	}, map[string]int64{"alpha": 13, "beta": 7})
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
