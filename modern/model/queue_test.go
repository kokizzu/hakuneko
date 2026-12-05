package model

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestPersistentChapterQueueRoundRobinSearchAndRecovery(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, connector := range []string{"alpha", "beta", "gamma"} {
		_, err := store.db.ExecContext(ctx, `INSERT INTO bookmarks(connector,manga_id,connector_name,title,imported_at) VALUES(?,?,?,?,?)`, connector, "manga-"+connector, connector, "Title "+connector, time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}
	}
	chapters := []struct {
		connector string
		mangaID   string
		chapterID string
		title     string
		state     string
	}{
		{"alpha", "manga-alpha", "a1", "Chapter 1", "queued"},
		{"alpha", "manga-alpha", "a2", "Chapter 2", "queued"},
		{"beta", "manga-beta", "b1", "Chapter 1", "queued"},
		{"gamma", "manga-gamma", "g1", "Chapter 1", "queued"},
	}
	for _, chapter := range chapters {
		if err := store.SaveChapter(ctx, chapter.connector, chapter.mangaID, chapter.chapterID, chapter.title, "en", chapter.state, "", ""); err != nil {
			t.Fatal(err)
		}
	}

	var order []string
	last := ""
	for range 4 {
		item, found, err := store.NextQueuedChapterAfter(ctx, last)
		if err != nil || !found {
			t.Fatalf("NextQueuedChapterAfter(%q) = found %v, err %v", last, found, err)
		}
		order = append(order, item.Connector)
		last = item.Connector
	}
	wantOrder := []string{"alpha", "beta", "gamma", "alpha"}
	for index := range wantOrder {
		if order[index] != wantOrder[index] {
			t.Fatalf("round-robin order = %v, want %v", order, wantOrder)
		}
	}

	items, total, err := store.SearchDownloadQueue(ctx, "beta", 10, 0)
	if err != nil || total != 1 || len(items) != 1 || items[0].Connector != "beta" {
		t.Fatalf("search queue = %#v, total %d, err %v; want beta item", items, total, err)
	}
	counts, err := store.QueueCounts(ctx)
	if err != nil || counts.Pending != 4 || counts.Downloading != 0 || counts.Failed != 0 {
		t.Fatalf("queue counts = %+v, err %v", counts, err)
	}

	if err := store.SaveChapter(ctx, "beta", "manga-beta", "b1", "Chapter 1", "en", "downloading", "", ""); err != nil {
		t.Fatal(err)
	}
	active, found, err := store.CurrentDownloadingChapter(ctx)
	if err != nil || !found || active.Connector != "beta" || active.ChapterID != "b1" || active.State != "downloading" {
		t.Fatalf("CurrentDownloadingChapter() = %+v, %v, %v; want beta/b1 downloading", active, found, err)
	}
	requeued, err := store.RequeueInterruptedDownloads(ctx)
	if err != nil || requeued != 1 {
		t.Fatalf("RequeueInterruptedDownloads() = %d, %v; want 1, nil", requeued, err)
	}
	if _, found, err := store.CurrentDownloadingChapter(ctx); err != nil || found {
		t.Fatalf("CurrentDownloadingChapter() after recovery = found %v, err %v; want no active row", found, err)
	}
	if err := store.SaveChapter(ctx, "gamma", "manga-gamma", "g1", "Chapter 1", "en", "error", "", "temporary failure"); err != nil {
		t.Fatal(err)
	}
	retried, err := store.RetryFailedChapter(ctx, "gamma", "manga-gamma", "g1")
	if err != nil || !retried {
		t.Fatalf("RetryFailedChapter() = %v, %v; want true, nil", retried, err)
	}
	retried, err = store.RetryFailedChapter(ctx, "gamma", "manga-gamma", "g1")
	if err != nil || retried {
		t.Fatalf("second RetryFailedChapter() = %v, %v; want false, nil", retried, err)
	}
	states, err := store.ListChapterQueueStates(ctx, "gamma", "manga-gamma")
	if err != nil || states["g1"].State != "queued" {
		t.Fatalf("queue states = %#v, err %v; want g1 queued", states, err)
	}
}
