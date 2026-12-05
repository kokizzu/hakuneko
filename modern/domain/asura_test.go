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

func TestAsuraConnectorMigratesLegacySeriesURLsAndReadsChaptersAndPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/comics/space-cheon-ma-3077":
			_, _ = fmt.Fprint(w, `<a href="/comics/space-cheon-ma-3077-ce13e3a9/chapter/117">Chapter 117 <span>2 days ago</span></a>`)
		case "/comics/space-cheon-ma-3077-ce13e3a9/chapter/117":
			_, _ = fmt.Fprint(w, `<div><img src="https://cdn.asurascans.com/asura-images/chapters/space-cheon-ma-3077/117/1.webp"><img data-src="https://cdn.asurascans.com/asura-images/chapters/space-cheon-ma-3077/117/2.webp"><img src="/logo.png"></div>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "asurascans", base: server.URL, kind: "asura", defaultLanguage: "en"}
	bookmark := model.Bookmark{
		Connector: "asurascans",
		MangaID:   "https://asuratoon.com/series/space-cheon-ma-3077",
		Title:     "Space Cheon-ma 3077",
	}
	client := testHTTPClient(server)
	chapters, err := connector.ListChapters(context.Background(), client, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || !strings.HasSuffix(chapters[0].ID, "/chapter/117") || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), client, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || !strings.HasSuffix(pages[0].URL, "/117/1.webp") || !strings.HasSuffix(pages[1].URL, "/117/2.webp") {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestAsuraConnectorUsesCurrentSiteBase(t *testing.T) {
	connector, ok := NewConnectors()["asurascans"].(siteConnector)
	if !ok {
		t.Fatal("asurascans connector is not a siteConnector")
	}
	if connector.base != "https://asurascans.com" || connector.kind != "asura" {
		t.Fatalf("asurascans config = %+v", connector)
	}
}

func TestFetchPreviewPageSendsOriginalChapterReferer(t *testing.T) {
	var gotReferer string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReferer = r.Header.Get("Referer")
		w.Header().Set("Content-Type", "image/webp")
		_, _ = fmt.Fprint(w, "preview image bytes")
	}))
	defer server.Close()

	scanner := NewScanner(nil, t.TempDir(), false, ".cbz")
	chapterURL := "https://asurascans.com/comics/example-ce13e3a9/chapter/1"
	data, contentType, err := scanner.FetchPreviewPage(context.Background(), Page{URL: server.URL, Referer: chapterURL})
	if err != nil {
		t.Fatal(err)
	}
	if gotReferer != chapterURL {
		t.Fatalf("preview Referer = %q, want %q", gotReferer, chapterURL)
	}
	if string(data) != "preview image bytes" || contentType != "image/webp" {
		t.Fatalf("preview response = (%q, %q)", data, contentType)
	}
}
