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

func TestListChapterQueueStatesIncludesChapterMetadata(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddBookmarks(ctx, []Bookmark{{Connector: "fixture", MangaID: "alpha", Title: "Manga Alpha"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "alpha", "chapter-4", "Chapter 4", "en", "error", "", "HTTP 404"); err != nil {
		t.Fatal(err)
	}
	states, err := store.ListChapterQueueStates(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if got := states["chapter-4"]; got.State != "error" || got.Title != "Chapter 4" || got.Language != "en" || got.Error != "HTTP 404" {
		t.Fatalf("failed chapter state = %+v; want title and language retained", got)
	}
}

func TestClaimQueuedChapterRoundRobinSkipsActiveSources(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, connector := range []string{"alpha", "beta", "gamma"} {
		if _, err := store.AddBookmarks(ctx, []Bookmark{{Connector: connector, MangaID: "manga-" + connector, Title: connector}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, chapter := range []struct{ connector, id string }{
		{"alpha", "a1"}, {"alpha", "a2"}, {"beta", "b1"}, {"beta", "b2"}, {"gamma", "g1"},
	} {
		if err := store.SaveChapter(ctx, chapter.connector, "manga-"+chapter.connector, chapter.id, chapter.id, "en", "queued", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(last string, active []string, want string) ChapterQueueItem {
		t.Helper()
		item, found, err := store.ClaimNextQueuedChapterAfter(ctx, last, active)
		if err != nil || !found {
			t.Fatalf("ClaimNextQueuedChapterAfter(%q, %v) = found %v, err %v", last, active, found, err)
		}
		if item.Connector != want || item.State != "downloading" {
			t.Fatalf("claimed item = %+v, want connector %q in downloading state", item, want)
		}
		return item
	}
	first := claim("", nil, "alpha")
	second := claim(first.Connector, []string{first.Connector}, "beta")
	third := claim(second.Connector, []string{first.Connector, second.Connector}, "gamma")
	if _, found, err := store.ClaimNextQueuedChapterAfter(ctx, third.Connector, []string{first.Connector, second.Connector, third.Connector}); err != nil || found {
		t.Fatalf("claim with all sources active = found %v, err %v; want no claim", found, err)
	}
	// When alpha releases, the cursor advances to alpha's next chapter while
	// beta and gamma remain active. It must not launch another beta chapter.
	fourth := claim(third.Connector, []string{second.Connector, third.Connector}, "alpha")
	if fourth.ChapterID != "a2" {
		t.Fatalf("second alpha item = %+v; want a2", fourth)
	}
	if _, found, err := store.ClaimNextQueuedChapterAfter(ctx, fourth.Connector, []string{first.Connector, second.Connector, third.Connector}); err != nil || found {
		t.Fatalf("claim while alpha/beta/gamma are active = found %v, err %v; want no claim", found, err)
	}
	fifth := claim(fourth.Connector, []string{first.Connector, third.Connector}, "beta")
	if fifth.ChapterID != "b2" {
		t.Fatalf("second beta item = %+v; want b2", fifth)
	}
}

func TestClaimQueuedChapterStartsLargestSourceAndUsesNaturalChapterOrder(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, bookmark := range []Bookmark{
		{Connector: "big", MangaID: "manga-big", Title: "Big queue"},
		{Connector: "middle", MangaID: "manga-middle", Title: "Middle queue"},
		{Connector: "small", MangaID: "manga-small", Title: "Small queue"},
	} {
		if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
			t.Fatal(err)
		}
	}
	for _, chapter := range []struct{ connector, mangaID, id, title string }{
		{"big", "manga-big", "chapter-1", "Chapter 1"},
		{"big", "manga-big", "chapter-10", "Chapter 10"},
		{"big", "manga-big", "chapter-11", "Chapter 11"},
		{"big", "manga-big", "chapter-2", "Chapter 2"},
		{"middle", "manga-middle", "chapter-1", "Chapter 1"},
		{"middle", "manga-middle", "chapter-2", "Chapter 2"},
		{"small", "manga-small", "chapter-1", "Chapter 1"},
	} {
		if err := store.SaveChapter(ctx, chapter.connector, chapter.mangaID, chapter.id, chapter.title, "en", "queued", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	complete := func(item ChapterQueueItem) {
		t.Helper()
		if err := store.SaveChapter(ctx, item.Connector, item.MangaID, item.ChapterID, item.Title, item.Language, "downloaded", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(last string, active []string, wantConnector, wantTitle string) ChapterQueueItem {
		t.Helper()
		item, found, err := store.ClaimNextQueuedChapterAfter(ctx, last, active)
		if err != nil || !found {
			t.Fatalf("ClaimNextQueuedChapterAfter(%q) = found %v, err %v", last, found, err)
		}
		if item.Connector != wantConnector || item.Title != wantTitle {
			t.Fatalf("claimed %s/%s, want %s/%s", item.Connector, item.Title, wantConnector, wantTitle)
		}
		return item
	}

	first := claim("", nil, "big", "Chapter 1")
	second := claim(first.Connector, []string{first.Connector}, "middle", "Chapter 1")
	third := claim(second.Connector, []string{first.Connector, second.Connector}, "small", "Chapter 1")
	if third.State != "downloading" {
		t.Fatalf("third item state = %q, want downloading", third.State)
	}
	if _, found, err := store.ClaimNextQueuedChapterAfter(ctx, third.Connector, []string{first.Connector, second.Connector, third.Connector}); err != nil || found {
		t.Fatalf("claim while all three connectors are active = found %v, err %v; want no claim", found, err)
	}
	complete(first)
	fourth := claim(third.Connector, []string{second.Connector, third.Connector}, "big", "Chapter 2")
	if fourth.State != "downloading" {
		t.Fatalf("fourth item state = %q, want downloading", fourth.State)
	}
}

func TestClaimQueuedChapterOrdersByChapterNumberAcrossVolumeLabels(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddBookmarks(ctx, []Bookmark{{Connector: "mangadex", MangaID: "manga-1", Title: "Manga"}}); err != nil {
		t.Fatal(err)
	}
	chapters := []struct{ id, title string }{
		{"ch54-2", "Ch.0054.2 Interlude (en)"},
		{"ch45", "Vol.09 Ch.0045 (en)"},
		{"ch46", "Ch.0046 (en)"},
		{"ch31", "Vol.07 Ch.0031 (en)"},
		{"ch28", "Vol.06 Ch.0028 (en)"},
		{"ch54-1", "Ch.0054.1 Interlude (en)"},
		{"ch54", "Ch.0054 (en)"},
		{"ch36", "Vol.08 Ch.0036 (en)"},
		{"ch29", "Vol.06 Ch.0029 (en)"},
	}
	for _, chapter := range chapters {
		if err := store.SaveChapter(ctx, "mangadex", "manga-1", chapter.id, chapter.title, "en", "queued", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"Vol.06 Ch.0028 (en)",
		"Vol.06 Ch.0029 (en)",
		"Vol.07 Ch.0031 (en)",
		"Vol.08 Ch.0036 (en)",
		"Vol.09 Ch.0045 (en)",
		"Ch.0046 (en)",
		"Ch.0054 (en)",
		"Ch.0054.1 Interlude (en)",
		"Ch.0054.2 Interlude (en)",
	}
	for index, title := range want {
		item, found, err := store.ClaimNextQueuedChapterAfter(ctx, "", nil)
		if err != nil || !found {
			t.Fatalf("claim %d = found %v, err %v", index, found, err)
		}
		if item.Title != title {
			t.Fatalf("claim %d returned %q, want %q", index, item.Title, title)
		}
		if err := store.SaveChapter(ctx, item.Connector, item.MangaID, item.ChapterID, item.Title, item.Language, "downloaded", "", ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchDownloadQueueSortsChapterLabelsNaturally(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddBookmarks(ctx, []Bookmark{{Connector: "fixture", MangaID: "series", Title: "Hero X Demon Queen"}}); err != nil {
		t.Fatal(err)
	}
	for _, chapter := range []struct{ id, title string }{
		{"ch1", "Chapter 1"},
		{"ch10", "Chapter 10"},
		{"ch11", "Chapter 11"},
		{"ch2", "Chapter 2"},
	} {
		if err := store.SaveChapter(ctx, "fixture", "series", chapter.id, chapter.title, "en", "queued", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE chapters SET updated_at=1 WHERE connector='fixture' AND manga_id='series'`); err != nil {
		t.Fatal(err)
	}
	items, total, err := store.SearchDownloadQueue(ctx, "Hero X Demon Queen", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Chapter 1", "Chapter 2", "Chapter 10", "Chapter 11"}
	if total != len(want) || len(items) != len(want) {
		t.Fatalf("queue result count = %d, items = %d; want %d", total, len(items), len(want))
	}
	for index, title := range want {
		if items[index].Title != title {
			t.Fatalf("queue item %d = %q, want %q", index, items[index].Title, title)
		}
	}
}

func TestQueueByConnectorCountsQueuedChaptersAndUniqueTitles(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, bookmark := range []Bookmark{
		{Connector: "nhentai", MangaID: "gallery-1", Title: "Gallery 1"},
		{Connector: "nhentai", MangaID: "gallery-2", Title: "Gallery 2"},
		{Connector: "mangahere", MangaID: "manga-1", Title: "Manga 1"},
		{Connector: "mangahere", MangaID: "manga-2", Title: "Manga 2"},
	} {
		if _, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil {
			t.Fatal(err)
		}
	}
	for _, chapter := range []struct{ connector, mangaID, id, state string }{
		{"nhentai", "gallery-1", "oneshot", "queued"},
		{"nhentai", "gallery-2", "oneshot", "queued"},
		{"nhentai", "gallery-2", "another-language", "queued"},
		{"nhentai", "gallery-2", "active", "downloading"},
		{"mangahere", "manga-1", "chapter-1", "queued"},
		{"mangahere", "manga-2", "chapter-1", "queued"},
		{"mangahere", "manga-2", "chapter-2", "error"},
	} {
		if err := store.SaveChapter(ctx, chapter.connector, chapter.mangaID, chapter.id, chapter.id, "en", chapter.state, "", "failed"); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.QueueByConnector(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []ChapterQueueConnectorSummary{
		{Connector: "nhentai", QueuedChapters: 3, QueuedTitles: 2, Downloading: 1},
		{Connector: "mangahere", QueuedChapters: 2, QueuedTitles: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("QueueByConnector() = %+v, want %+v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("QueueByConnector()[%d] = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestFailedQueueErrorsGroupByConnectorAndMessage(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, connector := range []string{"alpha", "beta"} {
		if _, err := store.AddBookmarks(ctx, []Bookmark{{Connector: connector, MangaID: "manga-" + connector, Title: connector}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, chapter := range []struct{ connector, id, failure string }{
		{"alpha", "a1", "no page images found"},
		{"alpha", "a2", "no page images found"},
		{"alpha", "a3", "tls: certificate signed by unknown authority"},
		{"beta", "b1", "no page images found"},
	} {
		if err := store.SaveChapter(ctx, chapter.connector, "manga-"+chapter.connector, chapter.id, chapter.id, "en", "error", "", chapter.failure); err != nil {
			t.Fatal(err)
		}
	}

	groups, err := store.FailedQueueErrors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 3 {
		t.Fatalf("failed queue error groups = %+v; want 3 connector/error groups", groups)
	}
	want := map[string]int{"alpha\x00no page images found": 2, "alpha\x00tls: certificate signed by unknown authority": 1, "beta\x00no page images found": 1}
	for _, group := range groups {
		key := group.Connector + "\x00" + group.Error
		if group.Count != want[key] {
			t.Fatalf("failed queue error group = %+v; want count %d", group, want[key])
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing failed queue error groups: %v", want)
	}
}
