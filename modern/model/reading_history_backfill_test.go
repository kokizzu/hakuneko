package model

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackfillReadingProgressIsIdempotentAndOptimistic(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []Bookmark{{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}}); err != nil {
		t.Fatal(err)
	}
	next := ReadingProgress{Connector: "fixture", MangaID: "alpha", ChapterID: "ch-3", TitleKey: "chapter 3 lang en", ChapterTitle: "Chapter 3", Status: ReadingStatusStarted, Page: 1}
	changed, err := store.BackfillReadingProgressIfUnchanged(ctx, next, nil)
	if err != nil || !changed {
		t.Fatalf("first insert = (%v, %v), want changed", changed, err)
	}
	changed, err = store.BackfillReadingProgressIfUnchanged(ctx, next, nil)
	if err != nil || changed {
		t.Fatalf("repeat insert = (%v, %v), want conflict skipped", changed, err)
	}

	baseline, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
	if err != nil || !found {
		t.Fatalf("read baseline = (%v, %v)", found, err)
	}
	if !baseline.UpdatedAt.IsZero() {
		t.Fatalf("legacy backfill timestamp = %v, want unknown", baseline.UpdatedAt)
	}
	bookmarks, _, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil || len(bookmarks) != 1 {
		t.Fatalf("list backfilled bookmark = (%d, %v), want one bookmark", len(bookmarks), err)
	}
	if bookmarks[0].LastReadAt != nil {
		t.Fatalf("bookmark last-read timestamp = %v, want unknown", bookmarks[0].LastReadAt)
	}
	bookmarkJSON, err := json.Marshal(bookmarks[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bookmarkJSON), `"lastReadAt"`) {
		t.Fatalf("bookmark JSON reports an unknown last-read timestamp: %s", bookmarkJSON)
	}
	intermediate := next
	intermediate.ChapterID = "ch-3.5"
	intermediate.TitleKey = "chapter 3.5 lang en"
	intermediate.ChapterTitle = "Chapter 3.5"
	changed, err = store.BackfillReadingProgressIfUnchanged(ctx, intermediate, &baseline)
	if err != nil || !changed {
		t.Fatalf("advance from unknown timestamp = (%v, %v), want changed", changed, err)
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "alpha", "ch-4", "chapter 4 lang en", "Chapter 4"); err != nil {
		t.Fatal(err)
	}
	older := next
	older.ChapterID = "ch-5"
	older.TitleKey = "chapter 5 lang en"
	older.ChapterTitle = "Chapter 5"
	changed, err = store.BackfillReadingProgressIfUnchanged(ctx, older, &baseline)
	if err != nil || changed {
		t.Fatalf("stale-plan update = (%v, %v), want unchanged", changed, err)
	}
	current, found, err := store.GetReadingProgress(ctx, "fixture", "alpha")
	if err != nil || !found || current.ChapterID != "ch-4" {
		t.Fatalf("concurrent current progress = (%+v, %v, %v), want chapter 4", current, found, err)
	}
}

func TestBackfillReadStatusRequiresExistingChapterCompletion(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []Bookmark{{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}}); err != nil {
		t.Fatal(err)
	}
	next := ReadingProgress{Connector: "fixture", MangaID: "alpha", ChapterID: "ch-3", TitleKey: "chapter 3 lang en", ChapterTitle: "Chapter 3", Status: ReadingStatusRead, Page: 1}
	if changed, err := store.BackfillReadingProgressIfUnchanged(ctx, next, nil); err == nil || changed {
		t.Fatalf("read state without proof = (%v, %v), want rejection", changed, err)
	}
	if err := store.SetChapterReadState(ctx, "fixture", "alpha", "ch-3", next.TitleKey, next.ChapterTitle, true); err != nil {
		t.Fatal(err)
	}
	if changed, err := store.BackfillReadingProgressIfUnchanged(ctx, next, nil); err != nil || !changed {
		t.Fatalf("read state with proof = (%v, %v), want inserted", changed, err)
	}
}
