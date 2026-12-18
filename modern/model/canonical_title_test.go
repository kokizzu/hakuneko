package model

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLinkCanonicalTitleSourcePreservesBookmarkAndTargetStorage(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.AddBookmarks(ctx, []Bookmark{
		{Connector: "primary", ConnectorName: "Primary", MangaID: "series-1", Title: "Time Before Time"},
		{Connector: "alternate", ConnectorName: "Alternate", MangaID: "series-2021", Title: "Time Before Time (2021-)"},
	})
	if err != nil {
		t.Fatal(err)
	}
	chapterPath := filepath.Join(root, "Time Before Time", "Issue 1.cbz")
	if err := os.MkdirAll(filepath.Dir(chapterPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapterPath, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, ExistingChapter{
		Connector: "primary", MangaID: "series-1", TitleKey: "issue-1 lang en", Title: "Issue 1", Path: chapterPath, PageCount: 31,
	}); err != nil {
		t.Fatal(err)
	}

	canonical, err := store.LinkCanonicalTitleSource(ctx, "alternate", "series-2021", "primary", "series-1")
	if err != nil {
		t.Fatal(err)
	}
	primary, err := store.CanonicalTitleForSource(ctx, "primary", "series-1")
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := store.CanonicalTitleForSource(ctx, "alternate", "series-2021")
	if err != nil {
		t.Fatal(err)
	}
	if canonical.ID != primary.ID || alternate.ID != primary.ID || canonical.DirectoryName != primary.DirectoryName || alternate.DirectoryName != primary.DirectoryName {
		t.Fatalf("canonical mappings diverged: returned=%+v primary=%+v alternate=%+v", canonical, primary, alternate)
	}
	bookmark, err := store.GetBookmark(ctx, "alternate", "series-2021")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Title != "Time Before Time (2021-)" {
		t.Fatalf("source bookmark title changed to %q; want original source identity retained", bookmark.Title)
	}
	downloaded, err := store.ListDownloadedChapters(ctx, "primary", "series-1")
	if err != nil || len(downloaded) != 1 || downloaded[0].PageCount != 31 {
		t.Fatalf("primary downloads after link = %+v, %v; want preserved 31-page chapter", downloaded, err)
	}

	// Linking the same source again is safe and idempotent.
	if _, err := store.LinkCanonicalTitleSource(ctx, "alternate", "series-2021", "primary", "series-1"); err != nil {
		t.Fatalf("repeat link: %v", err)
	}
	if err := store.syncCanonicalTitleSource(ctx, "alternate", "series-2021"); err != nil {
		t.Fatalf("refresh linked source metadata: %v", err)
	}
	afterSync, err := store.CanonicalTitleForSource(ctx, "alternate", "series-2021")
	if err != nil || afterSync.ID != primary.ID {
		t.Fatalf("manual source link after metadata refresh = %+v, %v; want %q", afterSync, err, primary.ID)
	}
}

func TestLinkCanonicalTitleSourcePreservesDownloadedAndReadData(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []Bookmark{
		{Connector: "primary", MangaID: "series-1", Title: "Time Before Time"},
		{Connector: "alternate", MangaID: "series-2021", Title: "Time Before Time (2021-)"},
	}); err != nil {
		t.Fatal(err)
	}
	primaryPath := filepath.Join(root, "old-primary-title", "primary", "Issue 1.cbz")
	alternatePath := filepath.Join(root, "old-alternate-title", "alternate", "Issue 2.cbz")
	for _, item := range []ExistingChapter{
		{Connector: "primary", MangaID: "series-1", TitleKey: "issue 1 lang en", Title: "Issue 1", Path: primaryPath, PageCount: 31},
		{Connector: "alternate", MangaID: "series-2021", TitleKey: "issue 2 lang en", Title: "Issue 2", Path: alternatePath, PageCount: 28},
	} {
		if err := os.MkdirAll(filepath.Dir(item.Path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(item.Path, []byte("fixture archive"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordDownloadedChapter(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordReadingProgressAtPage(ctx, "alternate", "series-2021", "issue-2", "issue 2 lang en", "Issue 2", 7); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChapterReadState(ctx, "alternate", "series-2021", "issue-1", "issue 1 lang en", "Issue 1", true); err != nil {
		t.Fatal(err)
	}

	canonical, err := store.LinkCanonicalTitleSource(ctx, "alternate", "series-2021", "primary", "series-1")
	if err != nil {
		t.Fatalf("link source with existing downloads and read history: %v", err)
	}
	primaryTitle, err := store.CanonicalTitleForSource(ctx, "primary", "series-1")
	if err != nil {
		t.Fatal(err)
	}
	if canonical.ID != primaryTitle.ID || canonical.DirectoryName != primaryTitle.DirectoryName {
		t.Fatalf("canonical source mapping = %+v; target = %+v", canonical, primaryTitle)
	}
	for _, expected := range []struct {
		connector string
		mangaID   string
		path      string
		pages     int
	}{
		{"primary", "series-1", primaryPath, 31},
		{"alternate", "series-2021", alternatePath, 28},
	} {
		downloaded, err := store.ListDownloadedChapters(ctx, expected.connector, expected.mangaID)
		if err != nil || len(downloaded) != 1 || downloaded[0].Path != expected.path || downloaded[0].PageCount != expected.pages {
			t.Fatalf("downloads for %s/%s = %+v, %v; want original path %q and %d pages", expected.connector, expected.mangaID, downloaded, err, expected.path, expected.pages)
		}
	}
	progress, found, err := store.GetReadingProgress(ctx, "alternate", "series-2021")
	if err != nil || !found || progress.ChapterID != "issue-2" || progress.Page != 7 {
		t.Fatalf("alternate reading progress after link = %+v, found=%t, err=%v; want Issue 2 page 7", progress, found, err)
	}
	readStates, err := store.ListChapterReadTitleKeys(ctx, "alternate", "series-2021")
	if err != nil || !readStates["issue 1 lang en"] {
		t.Fatalf("alternate read states after link = %+v, err=%v; want Issue 1 still read", readStates, err)
	}
	bookmark, err := store.GetBookmark(ctx, "alternate", "series-2021")
	if err != nil || bookmark.Title != "Time Before Time (2021-)" {
		t.Fatalf("source bookmark after link = %+v, %v; want original source title preserved", bookmark, err)
	}
}

func TestLinkCanonicalTitleSourceRefusesInProgressDownload(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []Bookmark{
		{Connector: "primary", MangaID: "series-1", Title: "Time Before Time"},
		{Connector: "alternate", MangaID: "series-2021", Title: "Time Before Time (2021-)"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "alternate", "series-2021", "issue-1", "Issue 1", "en", "downloading", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkCanonicalTitleSource(ctx, "alternate", "series-2021", "primary", "series-1"); err != ErrCanonicalTitleSourceActive {
		t.Fatalf("link source with an active download error = %v; want %v", err, ErrCanonicalTitleSourceActive)
	}
	primary, err := store.CanonicalTitleForSource(ctx, "primary", "series-1")
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := store.CanonicalTitleForSource(ctx, "alternate", "series-2021")
	if err != nil {
		t.Fatal(err)
	}
	if primary.ID == alternate.ID {
		t.Fatal("rejected active-download link changed the canonical title mapping")
	}
}

func TestNormalizeLibraryTitleUsesUnicodeCaseFoldAndWhitespace(t *testing.T) {
	got := NormalizeLibraryTitle("  Café\t ARC\u00a0")
	want := NormalizeLibraryTitle("CAFE\u0301   arc")
	if got == "" || got != want {
		t.Fatalf("NormalizeLibraryTitle() = %q and %q; want the same non-empty normalized title", got, want)
	}
	if NormalizeLibraryTitle("A-B") == NormalizeLibraryTitle("A B") {
		t.Fatal("title identity removed punctuation; only canonical Unicode, case, and whitespace normalization is allowed")
	}
}

func TestCanonicalTitleIndexGroupsExactNormalizedTitlesWithoutMergingSourceState(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.AddBookmarks(ctx, []Bookmark{
		{Connector: "fixture-a", ConnectorName: "Fixture A", MangaID: "a-1", Title: "Café Arc"},
		{Connector: "fixture-b", ConnectorName: "Fixture B", MangaID: "b-1", Title: "CAFE\u0301   ARC"},
		{Connector: "fixture-c", ConnectorName: "Fixture C", MangaID: "c-1", Title: "Cafe-Arc"},
	})
	if err != nil {
		t.Fatal(err)
	}

	sources, err := store.ListCanonicalTitleSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 3 {
		t.Fatalf("got %d source mappings, want all 3 original bookmarks", len(sources))
	}
	ids := map[string]string{}
	for _, source := range sources {
		ids[source.MangaID] = source.TitleID
		if source.DirectoryName == "" {
			t.Errorf("source %s has no canonical title directory", source.MangaID)
		}
	}
	if ids["a-1"] == "" || ids["a-1"] != ids["b-1"] {
		t.Errorf("Unicode/case/whitespace title aliases have different IDs: %+v", ids)
	}
	if ids["c-1"] == "" || ids["c-1"] == ids["a-1"] {
		t.Errorf("punctuation-distinct title was grouped: %+v", ids)
	}
	if _, err := store.GetBookmark(ctx, "fixture-a", "a-1"); err != nil {
		t.Errorf("source bookmark identity a-1 was not preserved: %v", err)
	}
	if _, err := store.GetBookmark(ctx, "fixture-b", "b-1"); err != nil {
		t.Errorf("source bookmark identity b-1 was not preserved: %v", err)
	}
}

func TestCanonicalTitlePrimaryUsesLatestKnownChapterAndKeepsAlternates(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.AddBookmarks(ctx, []Bookmark{
		{Connector: "fixture-a", ConnectorName: "Fixture A", MangaID: "a-1", Title: "Series"},
		{Connector: "fixture-b", ConnectorName: "Fixture B", MangaID: "b-1", Title: " series "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture-a", "a-1", []CachedChapter{{ID: "a-10", Title: "Chapter 10", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture-b", "b-1", []CachedChapter{{ID: "b-9", Title: "Chapter 9", Language: "en"}}); err != nil {
		t.Fatal(err)
	}

	sources, err := store.ListCanonicalTitleSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var primary string
	var alternates int
	for _, source := range sources {
		if source.TitleID != sources[0].TitleID {
			continue
		}
		if source.IsPrimary {
			primary = source.MangaID
		} else {
			alternates++
		}
	}
	if primary != "a-1" || alternates != 1 {
		t.Fatalf("primary=%q alternates=%d; want latest Chapter 10 source a-1 and one alternate", primary, alternates)
	}
	canonical, err := store.CanonicalTitleForSource(ctx, "fixture-b", "b-1")
	if err != nil {
		t.Fatal(err)
	}
	if canonical.PrimaryConnector != "fixture-a" || canonical.PrimaryMangaID != "a-1" {
		t.Fatalf("alternate lookup returned wrong canonical primary: %+v", canonical)
	}
}

func TestCanonicalTitlePrimaryOrdersCrossLabelEpisodeNumber(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.AddBookmarks(ctx, []Bookmark{
		{Connector: "webtoon", ConnectorName: "WEBTOON", MangaID: "webtoon-1", Title: "Mage & Demon Queen"},
		{Connector: "mangahere", ConnectorName: "MangaHere", MangaID: "mangahere-1", Title: "Mage & Demon Queen"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "webtoon", "webtoon-1", []CachedChapter{{ID: "episode-19", Title: "Episode 19", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "mangahere", "mangahere-1", []CachedChapter{{ID: "ch-189-5", Title: "Ch.189.5", Language: "en"}}); err != nil {
		t.Fatal(err)
	}

	sources, err := store.ListCanonicalTitleSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var primary string
	for _, source := range sources {
		if source.IsPrimary {
			primary = source.Connector
		}
	}
	if primary != "mangahere" {
		t.Fatalf("primary connector = %q; want MangaHere, whose Ch.189.5 is later than WEBTOON Episode 19", primary)
	}
}

func TestCanonicalTitlePromotesRemainingSourceWhenPrimaryIsRemoved(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.AddBookmarks(ctx, []Bookmark{
		{Connector: "fixture-a", ConnectorName: "Fixture A", MangaID: "a-1", Title: "Series"},
		{Connector: "fixture-b", ConnectorName: "Fixture B", MangaID: "b-1", Title: "series"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture-a", "a-1", []CachedChapter{{ID: "a-10", Title: "Chapter 10", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture-b", "b-1", []CachedChapter{{ID: "b-9", Title: "Chapter 9", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RemoveBookmark(ctx, "fixture-a", "a-1"); err != nil {
		t.Fatal(err)
	}

	sources, err := store.ListCanonicalTitleSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0].Connector != "fixture-b" || !sources[0].IsPrimary {
		t.Fatalf("remaining canonical sources = %+v; want fixture-b promoted as the only primary", sources)
	}
	title, err := store.CanonicalTitleForSource(ctx, "fixture-b", "b-1")
	if err != nil {
		t.Fatal(err)
	}
	if title.PrimaryConnector != "fixture-b" || title.PrimaryMangaID != "b-1" {
		t.Fatalf("canonical primary after removal = %s/%s; want fixture-b/b-1", title.PrimaryConnector, title.PrimaryMangaID)
	}
}
