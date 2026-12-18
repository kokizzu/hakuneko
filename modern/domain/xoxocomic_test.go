package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestXoxocomicListsIssuesInNumericOrderAndAllPages(t *testing.T) {
	const seriesPath = "/comic/test-series"
	const issuePath = "/comic/test-series/issue-2"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case seriesPath:
			_, _ = fmt.Fprint(w, `<html><head><script type="application/ld+json">{"@type":"ComicSeries","name":"Test Series","genre":"Sci-Fi, Action"}</script></head><body><a href="/comic/test-series/issue-10">Issue #10</a><a href="/comic/test-series/issue-2">Issue #2</a><a href="/comic/other/issue-1">Other</a><a href="https://example.com/comic/test-series/issue-3">external issue</a></body></html>`)
		case issuePath + "/all":
			_, _ = fmt.Fprint(w, `<html><body><div class="reading-detail"><div id="page_1" class="page-chapter"><img class="lazy" data-original="/comic/test-series/issue-2/293/1.jpg"></div><div id="page_2" class="page-chapter"><img class="lazy" data-original="/comic/test-series/issue-2/293/2.jpg"></div></div></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "xoxocomic", base: server.URL, kind: "xoxocomic", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "xoxocomic", MangaID: server.URL + seriesPath, Title: "test series"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Issue #2" || chapters[1].Title != "Issue #10" {
		t.Fatalf("chapters = %+v; want numeric issue order", chapters)
	}
	if chapters[0].MangaTitle != "Test Series" || !strings.Contains(strings.Join(chapters[0].MangaTags, ","), "Sci-Fi") {
		t.Fatalf("series metadata = %+v", chapters[0])
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != server.URL+issuePath+"/293/1.jpg" || pages[1].URL != server.URL+issuePath+"/293/2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
	if pages[0].Referer != chapters[0].ID || pages[1].Referer != chapters[0].ID {
		t.Fatalf("page referers = %+v; want issue URL %q", pages, chapters[0].ID)
	}
}

func TestXoxocomicReplacesIssueNavigationLabelsWithStableIssueTitles(t *testing.T) {
	const seriesPath = "/comic/animosity"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != seriesPath {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<html><head><script type="application/ld+json">{"@type":"ComicSeries","name":"Animosity"}</script></head><body><a href="/comic/animosity/issue-28">Latest Issue</a><a href="/comic/animosity/issue-1">Start Reading</a><a href="/comic/animosity/issue-2">Animosity Issue #2</a></body></html>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "xoxocomic", base: server.URL, kind: "xoxocomic", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "xoxocomic", MangaID: server.URL + seriesPath, Title: "Animosity"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Animosity Issue #1", "Animosity Issue #2", "Animosity Issue #28"}
	if len(chapters) != len(want) {
		t.Fatalf("got %d chapters; want %d: %+v", len(chapters), len(want), chapters)
	}
	for index, expected := range want {
		if chapters[index].Title != expected {
			t.Errorf("chapter %d title = %q; want %q", index, chapters[index].Title, expected)
		}
	}
}
