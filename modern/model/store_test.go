package model

import (
	"context"
	"testing"
	"time"
)

func TestDefaultMaxConcurrentDownloadsIsSixteen(t *testing.T) {
	if DefaultMaxConcurrentDownloads != 16 {
		t.Fatalf("default concurrent downloads = %d, want 16", DefaultMaxConcurrentDownloads)
	}
}

func TestImportLegacyIsNormalizedAndIdempotent(t *testing.T) {
	store, err := Open(t.TempDir() + "/library.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	data := []byte(`[
  {"title":{"connector":"MangaDex","manga":"Alpha"},"key":{"connector":"mangadex","manga":"uuid-a"}},
  {"title":{"connector":"Tsumino","manga":"Gamma"},"key":{"connector":"tsumino","manga":19740}},
  {"title":{"connector":"","manga":"invalid"},"key":{"connector":"","manga":""}}
]`)
	count, changed, err := store.ImportLegacy(context.Background(), "legacy.json", data)
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || !changed {
		t.Fatalf("first import = (%d, %v), want (2, true)", count, changed)
	}
	count, changed, err = store.ImportLegacy(context.Background(), "legacy.json", data)
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || changed {
		t.Fatalf("repeat import = (%d, %v), want (2, false)", count, changed)
	}

	summary, err := store.Summary(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if summary.Bookmarks != 2 || summary.Connectors != 2 {
		t.Fatalf("summary = %+v, want two bookmarks from two connectors", summary)
	}
	items, total, err := store.ListBookmarks(context.Background(), "Alpha", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].MangaID != "uuid-a" {
		t.Fatalf("search results = (%d, %+v), want one matching bookmark", total, items)
	}
	numeric, numericTotal, err := store.ListBookmarks(context.Background(), "Gamma", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if numericTotal != 1 || len(numeric) != 1 || numeric[0].MangaID != "19740" {
		t.Fatalf("numeric source ID = (%d, %+v), want string ID 19740", numericTotal, numeric)
	}
}

func TestReadingProgressKeepsStartedAndReadDistinct(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir() + "/library.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteReadingProgress(ctx, "fixture", "alpha", "chapter-1", "chapter 1 lang en", "Chapter 1"); err == nil {
		t.Fatal("unstarted chapter was marked read")
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-1", "chapter 1 lang en", "Chapter 1"); err != nil {
		t.Fatal(err)
	}
	assertStatus := func(want string) {
		t.Helper()
		progress, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
		if err != nil || !found || progress.Status != want {
			t.Fatalf("reading progress = %+v, found %v, error %v; want status %q", progress, found, err, want)
		}
		bookmarks, _, err := store.ListBookmarks(ctx, "", "fixture", 10, 0)
		if err != nil || len(bookmarks) != 1 || bookmarks[0].LastReadStatus != want {
			t.Fatalf("bookmark last-read status = %+v, error %v; want %q", bookmarks, err, want)
		}
	}
	assertStatus(ReadingStatusStarted)

	if err := store.CompleteReadingProgress(ctx, "fixture", "alpha", "chapter-1", "chapter 1 lang en", "Chapter 1"); err != nil {
		t.Fatal(err)
	}
	assertStatus(ReadingStatusRead)
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-1", "chapter 1 lang en", "Chapter 1"); err != nil {
		t.Fatal(err)
	}
	assertStatus(ReadingStatusRead)
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-2", "chapter 2 lang en", "Chapter 2"); err != nil {
		t.Fatal(err)
	}
	assertStatus(ReadingStatusStarted)
}

func TestBookmarkScanAttemptsAndRateLimitStatusPersist(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir() + "/library.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	data := []byte(`[
  {"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}},
  {"title":{"connector":"Fixture","manga":"Beta"},"key":{"connector":"fixture","manga":"beta"}}
]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", data); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := store.RecordBookmarkScanAttempt(ctx, "fixture", "alpha", now); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordBookmarkScanAttempt(ctx, "fixture", "beta", now.Add(-30*time.Hour)); err != nil {
		t.Fatal(err)
	}
	attempts, err := store.RecentBookmarkScanAttempts(ctx, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 || attempts[0].Connector != "fixture" || attempts[0].MangaID != "alpha" || !attempts[0].CheckedAt.Equal(now) {
		t.Fatalf("recent attempts = %+v, want only the recent Alpha attempt", attempts)
	}

	if err := store.SaveScanStatus(ctx, ScanStatus{State: "complete", RateLimitSkipped: 2}); err != nil {
		t.Fatal(err)
	}
	status, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.RateLimitSkipped != 2 {
		t.Fatalf("rate-limit skips = %d, want 2", status.RateLimitSkipped)
	}
}
