package domain

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

type fallbackFixtureConnector struct {
	id             string
	chapters       []Chapter
	pages          []Page
	chapterErr     error
	pageErr        error
	chapterCalls   int
	pageCalls      int
	lastBookmark   model.Bookmark
	lastPageSource string
}

func (c *fallbackFixtureConnector) ID() string { return c.id }

func (c *fallbackFixtureConnector) ListChapters(_ context.Context, _ *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	c.chapterCalls++
	c.lastBookmark = bookmark
	return c.chapters, c.chapterErr
}

func (c *fallbackFixtureConnector) ListPages(_ context.Context, _ *http.Client, chapter Chapter) ([]Page, error) {
	c.pageCalls++
	c.lastPageSource = chapter.ID
	return c.pages, c.pageErr
}

func TestSourceFallbackConnectorUsesVerifiedAlternateAndRoutesPages(t *testing.T) {
	primary := &fallbackFixtureConnector{id: "batoto", chapterErr: errors.New("source is closed")}
	alternative := &fallbackFixtureConnector{
		id:       "mangadex",
		chapters: []Chapter{{ID: "chapter-uuid", Title: "Vol. 01 Ch. 0001 Opening (en) [group]", Language: "en"}},
		pages:    []Page{{URL: "https://example.test/page.jpg"}},
	}
	connector := newSourceFallbackConnector("batoto", primary, alternative, map[string]string{"/series/1": "manga-uuid"})
	bookmark := model.Bookmark{Connector: "batoto", MangaID: "/series/1", Title: "Example"}

	chapters, err := connector.ListChapters(context.Background(), http.DefaultClient, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if primary.chapterCalls != 0 {
		t.Fatalf("primary connector calls = %d, want 0 for a configured dead source", primary.chapterCalls)
	}
	if alternative.chapterCalls != 1 || alternative.lastBookmark.Connector != "mangadex" || alternative.lastBookmark.MangaID != "manga-uuid" {
		t.Fatalf("alternate call = %d, bookmark = %+v", alternative.chapterCalls, alternative.lastBookmark)
	}
	if len(chapters) != 1 || chapters[0].Title != "Chapter 1" || chapters[0].Language != "en" {
		t.Fatalf("fallback chapters = %+v", chapters)
	}

	pages, err := connector.ListPages(context.Background(), http.DefaultClient, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if alternative.pageCalls != 1 || alternative.lastPageSource != "chapter-uuid" {
		t.Fatalf("alternate page call = %d, chapter ID = %q", alternative.pageCalls, alternative.lastPageSource)
	}
	if primary.pageCalls != 0 || !reflect.DeepEqual(pages, alternative.pages) {
		t.Fatalf("primary page calls = %d, pages = %+v", primary.pageCalls, pages)
	}
}

func TestSourceFallbackConnectorLeavesUnmappedBookmarksOnPrimary(t *testing.T) {
	primary := &fallbackFixtureConnector{id: "batoto", chapters: []Chapter{{ID: "chapter", Title: "Chapter 1"}}}
	alternative := &fallbackFixtureConnector{id: "mangadex"}
	connector := newSourceFallbackConnector("batoto", primary, alternative, map[string]string{"/series/1": "manga-uuid"})
	bookmark := model.Bookmark{Connector: "batoto", MangaID: "/series/2"}

	chapters, err := connector.ListChapters(context.Background(), http.DefaultClient, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if primary.chapterCalls != 1 || alternative.chapterCalls != 0 || len(chapters) != 1 || chapters[0].ID != "chapter" {
		t.Fatalf("primary calls = %d, alternate calls = %d, chapters = %+v", primary.chapterCalls, alternative.chapterCalls, chapters)
	}
}

func TestFallbackChapterNumber(t *testing.T) {
	tests := []struct {
		title string
		want  string
	}{
		{title: "Vol. 01 Ch. 0001 Opening (en) [group]", want: "1"},
		{title: "Ch. 001.50 Extra", want: "1.5"},
		{title: "Chapter 0", want: "0"},
		{title: "Oneshot", want: ""},
	}
	for _, test := range tests {
		t.Run(test.title, func(t *testing.T) {
			if got := fallbackChapterNumber(test.title); got != test.want {
				t.Fatalf("fallbackChapterNumber(%q) = %q, want %q", test.title, got, test.want)
			}
		})
	}
}

func TestNewConnectorsRegisterOnlyVerifiedFallbackRoutes(t *testing.T) {
	expected := map[string]map[string]sourceFallbackRoute{
		"batoto": {
			"/series/97336/bondage-play":            {connectorID: "mangadex", mangaID: "4dd06513-2bbb-4e0c-8313-d9e619afdfd2"},
			"/series/33411/love-junkies":            {connectorID: "mangadex", mangaID: "15e5a10e-f9f6-4e0f-b0fb-b14171b9054d"},
			"/series/26511/the-ruler-of-the-land":   {connectorID: "mangadex", mangaID: "8d522601-dd9c-4f12-8cee-b918c8ae0539"},
			"/series/109915/tada-de-wa-dakaremasen": {connectorID: "komikindo", mangaID: "/komik/tada-de-wa-dakaremasen/"},
		},
		"mangakakalotfun": {
			"astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem": {connectorID: "mangadex", mangaID: "e5b86815-b2f6-4f3e-a5ac-374a9423235f"},
		},
		"mangant": {
			"/manga/boys-abyss-32356": {connectorID: "mangadex", mangaID: "5439fe65-5b3a-420e-9ef4-27c9bcc49c5a"},
		},
	}
	connectors := NewConnectors()
	for sourceID, expectedRoutes := range expected {
		t.Run(sourceID, func(t *testing.T) {
			configured, ok := connectors[sourceID].(sourceFallbackConnector)
			if !ok {
				t.Fatalf("%s connector type = %T, want sourceFallbackConnector", sourceID, connectors[sourceID])
			}
			if configured.ID() != sourceID {
				t.Fatalf("wrapper ID = %q, want %q", configured.ID(), sourceID)
			}
			for oldID, wantRoute := range expectedRoutes {
				route, ok := configured.routes[oldID]
				if !ok || route != wantRoute {
					t.Errorf("route[%q] = %+v, present %v; want %+v", oldID, route, ok, wantRoute)
				}
				if _, ok := configured.alternatives[wantRoute.connectorID]; !ok {
					t.Errorf("alternate connector %q is not registered", wantRoute.connectorID)
				}
			}
			if len(configured.routes) != len(expectedRoutes) {
				t.Errorf("configured routes = %d, want %d", len(configured.routes), len(expectedRoutes))
			}
		})
	}
}
