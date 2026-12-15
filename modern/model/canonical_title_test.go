package model

import (
	"context"
	"path/filepath"
	"testing"
)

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
