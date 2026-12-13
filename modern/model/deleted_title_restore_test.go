package model

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreDeletedEmptyUnreadBookmarkRetainsAuditAndCanBeDeletedAgain(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	bookmark := Bookmark{Connector: "mangak", MangaID: "https://mangak.io/titles/abc12345-test", Title: "Test Manga"}
	if added, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one bookmark", added, err)
	}
	if _, _, err := store.RemoveBookmarkWithReason(ctx, bookmark.Connector, bookmark.MangaID, "temporary source probe"); err != nil {
		t.Fatal(err)
	}

	reason := "User confirmed the title is eligible; restore the mistaken probe deletion"
	restored, err := store.RestoreDeletedBookmark(ctx, bookmark.Connector, bookmark.MangaID, "MangaK", reason)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Connector != bookmark.Connector || restored.MangaID != bookmark.MangaID || restored.Title != bookmark.Title {
		t.Fatalf("restored bookmark = %+v; want original bookmark", restored)
	}
	if _, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
		t.Fatalf("GetBookmark() after restore: %v", err)
	}
	if _, found, err := store.GetDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil || found {
		t.Fatalf("active deletion after restore = found %v, err %v; want no active block", found, err)
	}
	var restoredAt sql.NullInt64
	var restoreReason string
	if err := store.db.QueryRowContext(ctx, `SELECT restored_at,restore_reason FROM deleted_titles WHERE connector=? AND manga_id=?`, bookmark.Connector, bookmark.MangaID).Scan(&restoredAt, &restoreReason); err != nil {
		t.Fatal(err)
	}
	if !restoredAt.Valid || restoreReason != reason {
		t.Fatalf("restoration audit = (%+v, %q); want timestamp and reason %q", restoredAt, restoreReason, reason)
	}

	if _, _, err := store.RemoveBookmarkWithReason(ctx, bookmark.Connector, bookmark.MangaID, "user removed it again"); err != nil {
		t.Fatal(err)
	}
	blocked, found, err := store.GetDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !found || blocked.Reason != "user removed it again" {
		t.Fatalf("new deletion record = %+v, found %v, err %v; want a fresh active tombstone", blocked, found, err)
	}
	var activeRestoredAt sql.NullInt64
	if err := store.db.QueryRowContext(ctx, `SELECT restored_at FROM deleted_titles WHERE connector=? AND manga_id=?`, bookmark.Connector, bookmark.MangaID).Scan(&activeRestoredAt); err != nil {
		t.Fatal(err)
	}
	if activeRestoredAt.Valid {
		t.Fatalf("restored_at after a new user deletion = %v; want NULL", activeRestoredAt.Int64)
	}
}

func TestRestoreDeletedBookmarkRejectsReadOrDownloadedTitles(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		markRead   bool
		addArchive bool
	}{
		{name: "started reading", markRead: true},
		{name: "has downloaded chapters", addArchive: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			bookmark := Bookmark{Connector: "fixture", MangaID: testCase.name, Title: "Protected Manga"}
			if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
				t.Fatal(err)
			}
			if testCase.markRead {
				if err := store.RecordReadingProgress(ctx, bookmark.Connector, bookmark.MangaID, "ch-1", "chapter-1", "Chapter 1"); err != nil {
					t.Fatal(err)
				}
			}
			if testCase.addArchive {
				archive := filepath.Join(t.TempDir(), "Chapter 1.cbz")
				if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := store.RecordDownloadedChapter(ctx, ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: "chapter-1", Title: "Chapter 1", Path: archive}); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := store.RemoveBookmarkWithReason(ctx, bookmark.Connector, bookmark.MangaID, "test deletion"); err != nil {
				t.Fatal(err)
			}
			if _, err := store.RestoreDeletedBookmark(ctx, bookmark.Connector, bookmark.MangaID, "Fixture", "explicit restore attempt"); err == nil {
				t.Fatal("RestoreDeletedBookmark() succeeded for protected title")
			}
			if _, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("GetBookmark() after rejected restore = %v; want sql.ErrNoRows", err)
			}
			if _, found, err := store.GetDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil || !found {
				t.Fatalf("GetDeletedTitle() after rejected restore = found %v, err %v; want active tombstone", found, err)
			}
		})
	}
}
