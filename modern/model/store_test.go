package model

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultMaxConcurrentDownloadsIsSixteen(t *testing.T) {
	if DefaultMaxConcurrentDownloads != 16 {
		t.Fatalf("default concurrent downloads = %d, want 16", DefaultMaxConcurrentDownloads)
	}
}

func TestStoreWriteTransactionsAcquireImmediateLock(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	other.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = other.Close() })
	if _, err := other.ExecContext(ctx, "PRAGMA busy_timeout=10"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `CREATE TABLE lock_probe (value INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM lock_probe").Scan(&count); err != nil {
		t.Fatal(err)
	}

	if _, err := other.ExecContext(ctx, "INSERT INTO lock_probe(value) VALUES(1)"); err == nil {
		t.Fatal("another connection committed after the write transaction opened; want the writer lock to be acquired before the read snapshot")
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO lock_probe(value) VALUES(2)"); err != nil {
		t.Fatalf("write after transaction read: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit immediate write transaction: %v", err)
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

func TestListBookmarksSearchesMultiwordTermsAcrossTags(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	bookmarks := []Bookmark{
		{Connector: "fixture", MangaID: "title-match", Title: "A B title"},
		{Connector: "fixture", MangaID: "tag-match", Title: "Tagged result", Tags: []string{"A", "B"}},
		{Connector: "fixture", MangaID: "tag-substring-match", Title: "Tag substring result", Tags: []string{"Tag A", "B C"}},
		{Connector: "fixture", MangaID: "long-title-match", Title: "A B C title"},
		{Connector: "fixture", MangaID: "only-a", Title: "Only A tag", Tags: []string{"A"}},
		{Connector: "fixture", MangaID: "only-b", Title: "Only B tag", Tags: []string{"B"}},
	}
	if added, err := store.AddBookmarks(ctx, bookmarks); err != nil || added != len(bookmarks) {
		t.Fatalf("AddBookmarks() = %d, %v; want %d bookmarks", added, err, len(bookmarks))
	}

	items, total, err := store.ListBookmarks(ctx, "A B", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || len(items) != 4 {
		t.Fatalf("multiword search returned total=%d items=%+v; want title phrase and all query terms matched across tags", total, items)
	}
	got := map[string]bool{}
	for _, item := range items {
		got[item.MangaID] = true
	}
	if !got["title-match"] || !got["tag-match"] || !got["tag-substring-match"] || !got["long-title-match"] || got["only-a"] || got["only-b"] {
		t.Fatalf("multiword search matches = %v; want the title substring, both tags, and matching tag substrings", got)
	}

	items, total, err = store.ListBookmarks(ctx, "A B C", "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("three-word search returned total=%d items=%+v; want title phrase and split tag substring matches", total, items)
	}
	got = map[string]bool{}
	for _, item := range items {
		got[item.MangaID] = true
	}
	if !got["long-title-match"] || !got["tag-substring-match"] {
		t.Fatalf("three-word search matches = %v; want long-title-match and tag-substring-match", got)
	}
}

func TestBookmarkLastDownloadedAtUsesNewestChapterFileTime(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	older := time.Date(2026, 11, 5, 1, 2, 0, 0, time.UTC)
	newer := time.Date(2026, 12, 6, 7, 8, 0, 0, time.UTC)
	entries := []ExistingChapter{
		{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: filepath.Join(t.TempDir(), "chapter-1.cbz")},
		{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 2 lang en", Title: "Chapter 2", Path: filepath.Join(t.TempDir(), "chapter-2.cbz")},
	}
	for index, entry := range entries {
		if err := os.WriteFile(entry.Path, []byte("archive"), 0o600); err != nil {
			t.Fatal(err)
		}
		modifiedAt := older
		if index == 1 {
			modifiedAt = newer
		}
		if err := os.Chtimes(entry.Path, modifiedAt, modifiedAt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ImportExistingChapters(ctx, entries); err != nil {
		t.Fatal(err)
	}
	items, total, err := store.ListBookmarks(ctx, "", "fixture", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].LastDownloadedAt == nil || !items[0].LastDownloadedAt.Equal(newer) {
		t.Fatalf("bookmark last downloaded = %+v, total %d; want %s", items, total, newer.Format(time.RFC3339))
	}
}

func TestDownloadedChapterPersistsArchiveSize(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "chapter.cbz")
	contents := []byte("cached archive size")
	if err := os.WriteFile(archive, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	item := ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: archive, PageCount: 3}
	if err := store.RecordDownloadedChapter(ctx, item); err != nil {
		t.Fatal(err)
	}
	var sizeBytes int64
	if err := store.db.QueryRowContext(ctx, `SELECT file_size_bytes FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.Connector, item.MangaID, item.TitleKey).Scan(&sizeBytes); err != nil {
		t.Fatal(err)
	}
	if sizeBytes != int64(len(contents)) {
		t.Fatalf("cached archive size = %d; want %d", sizeBytes, len(contents))
	}
}

func TestImportExistingArchiveDoesNotReplaceAnActiveDownload(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "alpha", "chapter-1", "Chapter 1", "en", "downloading", "", ""); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "chapter.cbz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	item := ExistingChapter{Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: archive, PageCount: 1}
	err = store.ImportExistingArchive(ctx, item, "chapter-1", "en")
	if !errors.Is(err, ErrChapterDownloadActive) {
		t.Fatalf("import active chapter error = %v; want ErrChapterDownloadActive", err)
	}
	state, path, found, err := store.ChapterState(ctx, "fixture", "alpha", "chapter-1", "en")
	if err != nil || !found || state != "downloading" || path != "" {
		t.Fatalf("active chapter state = %q %q found=%v err=%v; want unchanged downloading state", state, path, found, err)
	}
	if _, err := store.GetDownloadedChapter(ctx, "fixture", "alpha", item.TitleKey); err == nil {
		t.Fatal("active chapter import unexpectedly created a downloaded row")
	}
}

func TestMigrateDownloadedAtFromExistingDiscoveryTimestamp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	const discoveredAt int64 = 1790000000
	if _, err := db.Exec(`CREATE TABLE downloaded_chapters (
connector TEXT NOT NULL, manga_id TEXT NOT NULL, title_key TEXT NOT NULL, title TEXT NOT NULL,
download_path TEXT NOT NULL, page_count INTEGER NOT NULL DEFAULT 0, discovered_at INTEGER NOT NULL,
PRIMARY KEY (connector,manga_id,title_key))`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,page_count,discovered_at) VALUES('fixture','alpha','chapter 1 lang en','Chapter 1','/tmp/chapter.cbz',3,?)`, discoveredAt); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var downloadedAt int64
	if err := store.db.QueryRow(`SELECT downloaded_at FROM downloaded_chapters WHERE connector='fixture' AND manga_id='alpha'`).Scan(&downloadedAt); err != nil {
		t.Fatal(err)
	}
	if downloadedAt != discoveredAt {
		t.Fatalf("migrated downloaded_at = %d, want legacy discovery timestamp %d", downloadedAt, discoveredAt)
	}
}

func TestMigrateExistingDeletedTitlesAddsReason(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE deleted_titles (
connector TEXT NOT NULL,
manga_id TEXT NOT NULL,
title TEXT NOT NULL,
deleted_at INTEGER NOT NULL,
was_read INTEGER NOT NULL DEFAULT 0,
last_read_chapter TEXT NOT NULL DEFAULT '',
last_read_at INTEGER,
downloaded_chapters INTEGER NOT NULL DEFAULT 0,
PRIMARY KEY (connector,manga_id));
INSERT INTO deleted_titles(connector,manga_id,title,deleted_at) VALUES('fixture','alpha','Manga Alpha',1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var reason string
	if err := store.db.QueryRow(`SELECT reason FROM deleted_titles WHERE connector='fixture' AND manga_id='alpha'`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != "" {
		t.Fatalf("migrated reason = %q; want the empty legacy default", reason)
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
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "chapter-1", "chapter 1 lang en", "Chapter 1", 7); err != nil {
		t.Fatal(err)
	}
	assertStatus := func(want string, wantPage int) {
		t.Helper()
		progress, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
		if err != nil || !found || progress.Status != want || progress.Page != wantPage {
			t.Fatalf("reading progress = %+v, found %v, error %v; want status %q and page %d", progress, found, err, want, wantPage)
		}
		bookmarks, _, err := store.ListBookmarks(ctx, "", "fixture", 10, 0)
		if err != nil || len(bookmarks) != 1 || bookmarks[0].LastReadStatus != want || bookmarks[0].LastReadPage != wantPage {
			t.Fatalf("bookmark last-read progress = %+v, error %v; want %q at page %d", bookmarks, err, want, wantPage)
		}
	}
	assertStatus(ReadingStatusStarted, 7)

	if err := store.CompleteReadingProgressAtPage(ctx, "fixture", "alpha", "chapter-1", "chapter 1 lang en", "Chapter 1", 12); err != nil {
		t.Fatal(err)
	}
	assertStatus(ReadingStatusRead, 12)
	readChapters, err := store.ListChapterReadTitleKeys(ctx, "fixture", "alpha")
	if err != nil || !readChapters["chapter 1 lang en"] {
		t.Fatalf("completed chapter read states = %v, error %v; want Chapter 1 marked read", readChapters, err)
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-1", "chapter 1 lang en", "Chapter 1"); err != nil {
		t.Fatal(err)
	}
	assertStatus(ReadingStatusRead, 1)
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-2", "chapter 2 lang en", "Chapter 2"); err != nil {
		t.Fatal(err)
	}
	assertStatus(ReadingStatusStarted, 1)
}

func TestManualChapterReadStateDoesNotChangeResumeProgress(t *testing.T) {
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
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "alpha", "chapter-8", "chapter 8 lang en", "Chapter 8", 7); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChapterReadState(ctx, "fixture", "alpha", "chapter-3", "chapter 3 lang en", "Chapter 3", true); err != nil {
		t.Fatal(err)
	}
	progress, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
	if err != nil || !found || progress.ChapterID != "chapter-8" || progress.Page != 7 || progress.Status != ReadingStatusStarted {
		t.Fatalf("manual read changed saved resume position: %+v, found %v, error %v", progress, found, err)
	}
	readChapters, err := store.ListChapterReadTitleKeys(ctx, "fixture", "alpha")
	if err != nil || !readChapters["chapter 3 lang en"] || readChapters["chapter 8 lang en"] {
		t.Fatalf("manual chapter read states = %v, error %v; want only Chapter 3 marked read", readChapters, err)
	}
	if err := store.SetChapterReadState(ctx, "fixture", "alpha", "chapter-3", "chapter 3 lang en", "Chapter 3", false); err != nil {
		t.Fatal(err)
	}
	readChapters, err = store.ListChapterReadTitleKeys(ctx, "fixture", "alpha")
	if err != nil || readChapters["chapter 3 lang en"] {
		t.Fatalf("cleared chapter read state = %v, error %v", readChapters, err)
	}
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

	if err := store.SaveScanStatus(ctx, ScanStatus{State: "complete", RateLimitSkipped: 2, OneshotSkipped: 3}); err != nil {
		t.Fatal(err)
	}
	status, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.RateLimitSkipped != 2 {
		t.Fatalf("rate-limit skips = %d, want 2", status.RateLimitSkipped)
	}
	if status.OneshotSkipped != 3 {
		t.Fatalf("nHentai one-shot skips = %d, want 3", status.OneshotSkipped)
	}
}

func TestScanStatusMigrationAddsOneShotSkipCounter(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "legacy-library.sqlite")
	legacyDB, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacyDB.Exec(`CREATE TABLE scan_status (
  singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
  state TEXT NOT NULL DEFAULT 'idle',
  checked INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
  queued INTEGER NOT NULL DEFAULT 0,
  errors INTEGER NOT NULL DEFAULT 0,
  started_at INTEGER,
  updated_at INTEGER,
  last_error TEXT NOT NULL DEFAULT ''
);
INSERT INTO scan_status(singleton) VALUES (1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.SaveScanStatus(ctx, ScanStatus{State: "complete", OneshotSkipped: 4}); err != nil {
		t.Fatal(err)
	}
	status, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.OneshotSkipped != 4 {
		t.Fatalf("migrated one-shot skip count = %d, want 4", status.OneshotSkipped)
	}
}

func TestResetConnectorScanStateClearsOnlyRequestedSource(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir() + "/library.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	data := []byte(`[
  {"title":{"connector":"Asura","manga":"Alpha"},"key":{"connector":"asurascans","manga":"alpha"}},
  {"title":{"connector":"Asura","manga":"Beta"},"key":{"connector":"asurascans","manga":"beta"}},
  {"title":{"connector":"Fixture","manga":"Gamma"},"key":{"connector":"fixture","manga":"gamma"}}
]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", data); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, attempt := range []BookmarkScanAttempt{
		{Connector: "asurascans", MangaID: "alpha", CheckedAt: now},
		{Connector: "asurascans", MangaID: "beta", CheckedAt: now},
		{Connector: "fixture", MangaID: "gamma", CheckedAt: now},
	} {
		if err := store.RecordBookmarkScanAttempt(ctx, attempt.Connector, attempt.MangaID, attempt.CheckedAt); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetConnectorCooldown(ctx, "asurascans", now.Add(24*time.Hour), "old host failure"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetConnectorCooldown(ctx, "fixture", now.Add(24*time.Hour), "fixture failure"); err != nil {
		t.Fatal(err)
	}
	cleared, err := store.ResetConnectorScanState(ctx, "asurascans")
	if err != nil {
		t.Fatal(err)
	}
	if cleared != 2 {
		t.Fatalf("cleared attempts = %d, want 2 for Asura", cleared)
	}
	attempts, err := store.RecentBookmarkScanAttempts(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 || attempts[0].Connector != "fixture" {
		t.Fatalf("remaining scan attempts = %+v, want only the fixture attempt", attempts)
	}
	cooldowns, err := store.ActiveConnectorCooldowns(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := cooldowns["asurascans"]; found {
		t.Fatal("Asura cooldown still active after reset")
	}
	if _, found := cooldowns["fixture"]; !found {
		t.Fatal("reset unexpectedly cleared the fixture cooldown")
	}
}

func TestReadingProgressPersistsPerBookmark(t *testing.T) {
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

	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-3", "chapter 3 lang en", "Chapter 3"); err != nil {
		t.Fatal(err)
	}
	progress, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if !found || progress.ChapterID != "chapter-3" || progress.TitleKey != "chapter 3 lang en" || progress.ChapterTitle != "Chapter 3" || progress.UpdatedAt.IsZero() {
		t.Fatalf("reading progress = %+v, found=%v; want Chapter 3 for Alpha", progress, found)
	}

	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "chapter-4", "chapter 4 lang en", "Chapter 4"); err != nil {
		t.Fatal(err)
	}
	items, total, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("bookmark list = total %d, items %d; want two", total, len(items))
	}
	for _, item := range items {
		switch item.MangaID {
		case "alpha":
			if item.LastReadChapter != "Chapter 4" || item.LastReadChapterID != "chapter-4" || item.LastReadTitleKey != "chapter 4 lang en" || item.LastReadAt == nil {
				t.Errorf("Alpha bookmark reading progress = %+v", item)
			}
		case "beta":
			if item.LastReadChapter != "" || item.LastReadAt != nil {
				t.Errorf("Beta unexpectedly has reading progress: %+v", item)
			}
		}
	}
}

func TestCachedBookmarkChaptersRespectSearchAndSourceFilters(t *testing.T) {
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
	if err := store.ReplaceChapterCache(ctx, "fixture", "alpha", []CachedChapter{
		{ID: "alpha-1", Title: "Chapter 1", Language: "en"},
		{ID: "alpha-2", Title: "Chapter 2", Language: "en"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "beta", []CachedChapter{{ID: "beta-1", Title: "Chapter 1", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	chapters, err := store.ListCachedBookmarkChapters(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 {
		t.Fatalf("cached chapter count = %d, want 3 across both bookmarks", len(chapters))
	}
	filtered, err := store.ListCachedBookmarkChapters(ctx, "Alpha", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 2 || filtered[0].MangaID != "alpha" || filtered[1].MangaID != "alpha" {
		t.Fatalf("filtered cached chapters = %#v, want Alpha's two chapters", filtered)
	}
}
