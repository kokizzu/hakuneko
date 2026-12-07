package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestExcludeDeletedBookmarksKeepsImportingActiveTitles(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	deleted := model.Bookmark{Connector: "fixture", MangaID: "deleted", Title: "Deleted title"}
	active := model.Bookmark{Connector: "fixture", MangaID: "active", Title: "Active title"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{deleted, active}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RemoveBookmarkWithReason(ctx, deleted.Connector, deleted.MangaID, "duplicate source"); err != nil {
		t.Fatal(err)
	}

	gotActive, gotBlocked, err := excludeDeletedBookmarks(ctx, store, []model.Bookmark{deleted, active})
	if err != nil {
		t.Fatal(err)
	}
	if len(gotActive) != 1 || gotActive[0].MangaID != active.MangaID {
		t.Fatalf("active bookmarks = %+v; want only %q", gotActive, active.MangaID)
	}
	if len(gotBlocked) != 1 || gotBlocked[0].Bookmark.MangaID != deleted.MangaID {
		t.Fatalf("blocked bookmarks = %+v; want %q", gotBlocked, deleted.MangaID)
	}
	if !strings.Contains(gotBlocked[0].Warning, "re-download is blocked") || !strings.Contains(gotBlocked[0].Warning, "duplicate source") {
		t.Fatalf("blocked warning = %q; expected the dated deletion warning and reason", gotBlocked[0].Warning)
	}
	if _, found, err := store.GetDeletedTitle(ctx, deleted.Connector, deleted.MangaID); err != nil || !found {
		t.Fatalf("deletion record found=%v, err=%v; import filtering must preserve it", found, err)
	}
}
