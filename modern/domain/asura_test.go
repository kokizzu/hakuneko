package domain

import (
	"context"
	"fmt"
	"io"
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
	data, contentType, err := scanner.FetchPreviewPage(context.Background(), "asurascans", Page{URL: server.URL, Referer: chapterURL})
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

func TestScannerCookieJarIsIsolatedPerConnector(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/set" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: r.URL.Query().Get("value"), Path: "/"})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		cookie, err := r.Cookie("session")
		if err != nil {
			http.Error(w, "missing session cookie", http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, cookie.Value)
	}))
	defer server.Close()

	scanner := NewScanner(nil, t.TempDir(), false, ".cbz")
	request := func(connector, address string) string {
		t.Helper()
		response, err := scanner.clientFor(connector).Get(address)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			t.Fatalf("request %s returned HTTP %d: %s", address, response.StatusCode, body)
		}
		return string(body)
	}
	request("nhentai", server.URL+"/set?value=nhentai-session")
	request("asurascans", server.URL+"/set?value=asura-session")
	if request("nhentai", server.URL+"/read") != "nhentai-session" {
		t.Fatal("nHentai did not retain its own session cookie")
	}
	if request("asurascans", server.URL+"/read") != "asura-session" {
		t.Fatal("Asura did not retain its own session cookie")
	}
	if scanner.clientFor("nhentai") != scanner.clientFor("nhentai") || scanner.clientFor("nhentai") == scanner.clientFor("asurascans") {
		t.Fatal("HTTP clients are not reused within a connector and isolated between connectors")
	}
}
