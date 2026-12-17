package domain

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRemoveBookmarkDeletesPreviewedFilesAndBlocksFutureQueue(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "ch-7", "chapter-7", "Chapter 7"); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteReadingProgress(ctx, "fixture", "alpha", "ch-7", "chapter-7", "Chapter 7"); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	chapterPath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 7.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-7", Title: "Chapter 7", Path: chapterPath,
	}); err != nil {
		t.Fatal(err)
	}
	scanner := NewScanner(store, downloadDir, false, ".cbz")
	preview, paths, err := scanner.PreviewBookmarkRemoval(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Title != bookmark.Title || len(paths) != 1 || paths[0] != chapterPath {
		t.Fatalf("preview = %+v, %v; expected one exact file %s", preview, paths, chapterPath)
	}

	reason := "Finished reading and clearing the local copy"
	deleted, cleanupErrors, err := scanner.RemoveBookmarkWithReason(ctx, "fixture", "alpha", paths, reason)
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanupErrors) != 0 {
		t.Fatalf("cleanup errors = %v", cleanupErrors)
	}
	if deleted.Title != bookmark.Title || !deleted.WasRead || deleted.LastReadChapter != "Chapter 7" || deleted.Reason != reason || deleted.DeletedAt.IsZero() {
		t.Fatalf("deletion record = %+v", deleted)
	}
	if _, err := os.Stat(chapterPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("chapter file still exists; stat error = %v", err)
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("bookmark remains after removal: %v", err)
	}
	deleted, found, err := store.GetDeletedTitle(ctx, "fixture", "alpha")
	if err != nil || !found || !deleted.WasRead {
		t.Fatalf("persisted deletion record = %+v, found %v, error %v", deleted, found, err)
	}
	if _, err := scanner.QueueMangaChapters(ctx, bookmark, []string{"chapter-8"}); err == nil {
		t.Fatal("QueueMangaChapters() did not block a deleted title")
	} else {
		var deletedErr *model.DeletedTitleError
		if !errors.As(err, &deletedErr) {
			t.Fatalf("queue error = %v; want DeletedTitleError", err)
		}
	}
}

func TestRemoveBookmarkRequiresFreshExactFilePreview(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	chapterPath := filepath.Join(root, "downloads", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-1", Title: "Chapter 1", Path: chapterPath,
	}); err != nil {
		t.Fatal(err)
	}
	scanner := NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	_, current, err := scanner.PreviewBookmarkRemoval(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := scanner.RemoveBookmark(ctx, "fixture", "alpha", nil); err == nil {
		t.Fatal("RemoveBookmark() accepted a stale file selection")
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); err != nil {
		t.Fatalf("bookmark was removed after stale preview: %v", err)
	}
	if _, err := os.Stat(chapterPath); err != nil {
		t.Fatalf("file was removed after stale preview: %v", err)
	}
	if _, _, err := scanner.RemoveBookmark(ctx, "fixture", "alpha", current); err != nil {
		t.Fatalf("RemoveBookmark() with fresh preview: %v", err)
	}
	deleted, found, err := store.GetDeletedTitle(ctx, "fixture", "alpha")
	if err != nil || !found {
		t.Fatalf("deletion record missing after fresh preview: found=%v error=%v", found, err)
	}
	if time.Since(deleted.DeletedAt) > time.Minute {
		t.Fatal("deletion record timestamp is not recent")
	}
}

func TestDeleteDownloadedChapterFilesPreservesSelectedArchivesAndReadProgress(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "zazamanga", MangaID: "loner-life", Title: "Loner Life"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, bookmark.Connector, bookmark.MangaID, "chapter-56-1", "chapter 56.1 lang en", "Chapter 56.1", 4); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	paths := map[string]string{
		"Chapter 56.1": filepath.Join(downloadDir, "Loner Life", "Chapter 56.1.cbz"),
		"Chapter 57.1": filepath.Join(downloadDir, "Loner Life", "Chapter 57.1.cbz"),
		"Chapter 10":   filepath.Join(downloadDir, "Loner Life", "Chapter 10.cbz"),
	}
	cached := make([]model.CachedChapter, 0, len(paths))
	for title, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
			t.Fatal(err)
		}
		chapterID := "chapter-" + strings.TrimPrefix(title, "Chapter ")
		titleKey := strings.ToLower(title) + " lang en"
		cached = append(cached, model.CachedChapter{ID: chapterID, Title: title, Language: "en"})
		if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapterID, title, "en", "downloaded", path, ""); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: title, Path: path, PageCount: 2,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, cached); err != nil {
		t.Fatal(err)
	}
	scanner := NewScanner(store, downloadDir, false, ".cbz")
	_, allPaths, err := scanner.PreviewBookmarkRemoval(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || len(allPaths) != 3 {
		t.Fatalf("removal preview = %v, %v; want three tracked files", allPaths, err)
	}

	const reason = "Only Chapters 56.1 and 57.1 were requested"
	deleted, cleanupErrors, err := scanner.DeleteDownloadedChapterFiles(ctx, bookmark.Connector, bookmark.MangaID, []string{paths["Chapter 10"]}, reason)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteDownloadedChapterFiles() = %d, %v; want one deleted chapter", deleted, err)
	}
	if len(cleanupErrors) != 0 {
		t.Fatalf("cleanup errors = %v", cleanupErrors)
	}
	if _, err := os.Stat(paths["Chapter 10"]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selected unwanted archive still exists; stat error = %v", err)
	}
	for _, title := range []string{"Chapter 56.1", "Chapter 57.1"} {
		if _, err := os.Stat(paths[title]); err != nil {
			t.Fatalf("kept %s archive: %v", title, err)
		}
	}
	remaining, err := store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("remaining downloaded chapters = %d, %v; want 2", len(remaining), err)
	}
	state, path, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-10", "en")
	if err != nil || !found || state != "skipped" || path != "" {
		t.Fatalf("removed chapter state = %q, %q, found=%v, err=%v; want skipped without stale path", state, path, found, err)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || states["chapter-10"].State != "skipped" || states["chapter-10"].Error != reason {
		t.Fatalf("removed chapter queue state = %+v, err=%v", states["chapter-10"], err)
	}
	progress, found, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !found || progress.ChapterID != "chapter-56-1" || progress.Page != 4 || progress.Status != model.ReadingStatusStarted {
		t.Fatalf("reading progress = %+v, found=%v, err=%v; want unchanged Chapter 56.1 page 4", progress, found, err)
	}
}

func TestDeleteDownloadedChapterFilesSkipsCachedChapterWhenImportedArchiveHasNoQueueRow(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "mangahere", MangaID: "/manga/beast-tamer/", Title: "Beast Tamer"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "downloads", "Beast Tamer", "Ch.017.cbz")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: "ch 017 lang en", Title: "Ch.017", Path: path,
	}); err != nil {
		t.Fatal(err)
	}
	const chapterID = "https://www.mangahere.cc/manga/beast-tamer/c017/1.html"
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []model.CachedChapter{{
		ID: chapterID, Title: "Ch.017", Language: "en",
	}}); err != nil {
		t.Fatal(err)
	}

	const reason = "zero-byte archive; matching English chapter already exists on another source"
	scanner := NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	deleted, cleanupErrors, err := scanner.DeleteDownloadedChapterFiles(ctx, bookmark.Connector, bookmark.MangaID, []string{path}, reason)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteDownloadedChapterFiles() = %d, %v; want one deleted archive", deleted, err)
	}
	if len(cleanupErrors) != 0 {
		t.Fatalf("cleanup errors = %v", cleanupErrors)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted zero-byte archive still exists; stat error = %v", err)
	}
	state, downloadPath, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapterID, "en")
	if err != nil || !found || state != "skipped" || downloadPath != "" {
		t.Fatalf("deleted chapter state = %q, %q, found=%v, err=%v; want persisted skipped state", state, downloadPath, found, err)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || states[chapterID].State != "skipped" || states[chapterID].Error != reason {
		t.Fatalf("deleted chapter queue state = %+v, err=%v; want reason-bearing skip", states[chapterID], err)
	}
	status := model.ScanStatus{}
	if err := scanner.queueChapter(ctx, bookmark, Chapter{ID: chapterID, Title: "Ch.017", Language: "en"}, &status); err != nil {
		t.Fatal(err)
	}
	if status.Queued != 0 {
		t.Fatalf("automatic scan requeued skipped chapter: status = %+v", status)
	}
}

func TestDeleteDownloadsOnlyKeepsBookmarkAndAllowsAutomaticRedownload(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "ch-3", "chapter-3", "Chapter 3"); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	chapterPath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 3.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-3", Title: "Chapter 3", Path: chapterPath,
	}); err != nil {
		t.Fatal(err)
	}
	scanner := NewScanner(store, downloadDir, false, ".cbz")
	_, paths, err := scanner.PreviewBookmarkRemoval(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	count, cleanupErrors, err := scanner.DeleteBookmarkDownloads(ctx, "fixture", "alpha", paths)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || len(cleanupErrors) != 0 {
		t.Fatalf("deleted count=%d cleanup errors=%v", count, cleanupErrors)
	}
	if _, err := os.Stat(chapterPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("downloaded file remains; stat error = %v", err)
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); err != nil {
		t.Fatalf("delete-only removed the bookmark: %v", err)
	}
	if _, found, err := store.GetDeletedTitle(ctx, "fixture", "alpha"); err != nil || found {
		t.Fatalf("delete-only should not create a deletion block; found=%v error=%v", found, err)
	}
	if _, found, err := store.GetReadingProgress(ctx, "fixture", "alpha"); err != nil || !found {
		t.Fatalf("delete-only lost reading progress; found=%v error=%v", found, err)
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatalf("bookmark should remain eligible for future downloads: %v", err)
	}
}

func TestBookmarkRemovalDoesNotWaitForDownloadOfDifferentTitle(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []model.Bookmark{
		{Connector: "fixture", MangaID: "active", Title: "Active download"},
		{Connector: "fixture", MangaID: "target", Title: "Removal target"},
	}
	if _, err := store.AddBookmarks(ctx, bookmarks); err != nil {
		t.Fatal(err)
	}

	scanner := NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	started := make(chan string, 1)
	pageRelease := make(chan struct{})
	connector := parallelQueueFixtureConnector{id: "fixture", started: started, release: pageRelease}
	downloadContext, cancelDownload := context.WithCancel(ctx)
	defer cancelDownload()
	downloadDone := make(chan error, 1)
	go func() {
		downloadDone <- scanner.downloadChapter(downloadContext, connector, bookmarks[0], Chapter{ID: "chapter-1", Title: "Chapter 1"}, "chapter 1")
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("fixture download did not reach the in-progress page listing")
	}

	previewDone := make(chan error, 1)
	go func() {
		_, _, err := scanner.PreviewBookmarkRemoval(ctx, "fixture", "target")
		previewDone <- err
	}()
	select {
	case err := <-previewDone:
		if err != nil {
			t.Fatalf("PreviewBookmarkRemoval() = %v", err)
		}
	case <-time.After(250 * time.Millisecond):
		cancelDownload()
		<-downloadDone
		<-previewDone
		t.Fatal("removing another title waited behind the unrelated active download")
	}

	cancelDownload()
	if err := <-downloadDone; err == nil {
		t.Fatal("cancelled fixture download unexpectedly succeeded")
	}
}

func TestDetachBookmarkPreservesFilesAndFullReadHistory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "ch-7", "chapter-7", "Chapter 7", 18); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteReadingProgressAtPage(ctx, "fixture", "alpha", "ch-7", "chapter-7", "Chapter 7", 42); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	chapterPath := filepath.Join(downloadDir, "Manga Alpha", "Chapter 7.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter-7", Title: "Chapter 7", Path: chapterPath,
	}); err != nil {
		t.Fatal(err)
	}

	scanner := NewScanner(store, downloadDir, false, ".cbz")
	_, paths, err := scanner.PreviewBookmarkRemoval(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	deleted, preservedFiles, err := scanner.DetachBookmarkWithReason(ctx, "fixture", "alpha", paths, "Moved to a verified alternate connector")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.Title != bookmark.Title || !deleted.WasRead || deleted.LastReadStatus != model.ReadingStatusRead || deleted.LastReadPage != 42 || deleted.DownloadedChapters != 1 {
		t.Fatalf("detached history = %+v", deleted)
	}
	if len(preservedFiles) != 1 || preservedFiles[0] != chapterPath {
		t.Fatalf("preserved files = %v; want exactly %s", preservedFiles, chapterPath)
	}
	if len(deleted.PreservedFiles) != 1 || deleted.PreservedFiles[0] != chapterPath {
		t.Fatalf("persisted preserved files = %v; want exactly %s", deleted.PreservedFiles, chapterPath)
	}
	if _, err := os.Stat(chapterPath); err != nil {
		t.Fatalf("detach removed the local chapter file: %v", err)
	}
	if _, err := store.GetBookmark(ctx, "fixture", "alpha"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("bookmark remains after detach: %v", err)
	}
	persisted, found, err := store.GetDeletedTitle(ctx, "fixture", "alpha")
	if err != nil || !found || persisted.LastReadPage != 42 || persisted.LastReadStatus != model.ReadingStatusRead || len(persisted.PreservedFiles) != 1 {
		t.Fatalf("persisted detachment = %+v, found=%v, error=%v", persisted, found, err)
	}
	if _, err := scanner.QueueMangaChapters(ctx, bookmark, []string{"chapter-8"}); err == nil {
		t.Fatal("QueueMangaChapters() did not block a detached title")
	}
}
