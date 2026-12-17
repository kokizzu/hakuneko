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

func TestSkipCachedChapterWithoutQueueRowPersistsForAutomaticScans(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "mangahere", MangaID: "/manga/beast-tamer/", Title: "Beast Tamer"}
	if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	const chapterID = "https://www.mangahere.cc/manga/beast-tamer/c017/1.html"
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []CachedChapter{{ID: chapterID, Title: "Ch.017", Language: "en"}}); err != nil {
		t.Fatal(err)
	}

	const reason = "zero-byte legacy archive; alternate source already has this chapter"
	skipped, err := store.SkipQueuedChapters(ctx, bookmark.Connector, bookmark.MangaID, []string{chapterID}, reason)
	if err != nil || skipped != 1 {
		t.Fatalf("SkipQueuedChapters() = %d, %v; want one cached available chapter skipped", skipped, err)
	}
	state, path, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapterID, "en")
	if err != nil || !found || state != "skipped" || path != "" {
		t.Fatalf("saved chapter state = %q, %q, found=%v, err=%v; want persisted skipped state", state, path, found, err)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || states[chapterID].State != "skipped" || states[chapterID].Error != reason {
		t.Fatalf("queue state = %+v, err=%v; want reason-bearing skip", states[chapterID], err)
	}
}
