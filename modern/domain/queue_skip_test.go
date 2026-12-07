package domain

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestAutomaticQueueScanDoesNotRequeueSkippedDuplicate(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	const reason = "already downloaded from another source"
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "Chapter 1", "en", "skipped", "", reason); err != nil {
		t.Fatal(err)
	}

	status := model.ScanStatus{}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	if err := scanner.queueChapter(ctx, bookmark, Chapter{ID: "chapter-1", Title: "Chapter 1", Language: "en"}, &status); err != nil {
		t.Fatal(err)
	}
	state, _, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "en")
	if err != nil || !found || state != "skipped" || status.Queued != 0 {
		t.Fatalf("automatic scan state = %q, found=%v, queued=%d, err=%v; want skipped and no new queue item", state, found, status.Queued, err)
	}
}
