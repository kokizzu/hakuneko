package model

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSkipQueuedOrFailedChaptersOnlySkipsPendingRowsAndPersistsReason(t *testing.T) {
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
	for _, item := range []struct{ id, state string }{{"queued", "queued"}, {"failed", "error"}, {"active", "downloading"}} {
		if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, item.id, item.id, "en", item.state, "", ""); err != nil {
			t.Fatal(err)
		}
	}

	const reason = "duplicate chapter already exists in another source"
	skipped, err := store.SkipQueuedChapters(ctx, bookmark.Connector, bookmark.MangaID, []string{"queued", "queued", "failed", "active", "missing"}, reason)
	if err != nil || skipped != 2 {
		t.Fatalf("SkipQueuedChapters() = %d, %v; want queued and failed rows skipped", skipped, err)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if state := states["queued"]; state.State != "skipped" || state.Error != reason {
		t.Fatalf("skipped row = %+v; want persisted skipped state and reason", state)
	}
	if state := states["failed"]; state.State != "skipped" || state.Error != reason {
		t.Fatalf("failed row = %+v; want persisted skipped state and reason", state)
	}
	if state := states["active"]; state.State != "downloading" {
		t.Fatalf("active row = %+v; skip changed an in-progress download", state)
	}
	if _, found := states["missing"]; found {
		t.Fatalf("missing chapter unexpectedly appeared in queue states: %+v", states["missing"])
	}
}
