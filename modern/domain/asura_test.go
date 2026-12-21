package domain

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	if chapters[0].Title != "Chapter 117" {
		t.Fatalf("chapter title = %q, want the stable title without its relative age label", chapters[0].Title)
	}
	pages, err := connector.ListPages(context.Background(), client, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || !strings.HasSuffix(pages[0].URL, "/117/1.webp") || !strings.HasSuffix(pages[1].URL, "/117/2.webp") {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestAsuraCleanChapterTitleRemovesRelativeAgeLabels(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "last week", input: "Chapter 10 last week", want: "Chapter 10"},
		{name: "numbered weeks", input: "Chapter 213 A Strange Connection (3) 2 weeks ago", want: "Chapter 213 A Strange Connection (3)"},
		{name: "unlabelled title", input: "Chapter 339 Side Stories 1: Two Women <1>", want: "Chapter 339 Side Stories 1: Two Women <1>"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := CleanAsuraChapterTitle(test.input); got != test.want {
				t.Fatalf("CleanAsuraChapterTitle(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

type testHTTPHostRewrite struct {
	host   string
	target string
	base   http.RoundTripper
}

func (transport testHTTPHostRewrite) RoundTrip(request *http.Request) (*http.Response, error) {
	if normalizeSourceHost(request.URL.Hostname()) == transport.host {
		target, err := url.Parse(transport.target)
		if err != nil {
			return nil, err
		}
		request = request.Clone(request.Context())
		request.URL.Scheme = target.Scheme
		request.URL.Host = target.Host
		request.Host = target.Host
	}
	return transport.base.RoundTrip(request)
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

func TestAsuraWornAndTornFallsBackToKomaScansWhenAsuraBlocks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/comics/worn-and-torn-newbie":
			http.Error(w, "blocked", http.StatusForbidden)
		case r.URL.Path == "/en/series/worn-and-torn-newbie" && r.URL.Query().Get("chapters") == "":
			_, _ = fmt.Fprint(w, `<a data-koma-chapter-navigation="document" href="/en/read/worn-and-torn-newbie/chapter-3">Chapter 3</a><a data-koma-chapter-navigation="document" href="/en/read/unrelated-series/chapter-99">Unrelated Chapter 99</a><a href="/en/series/unrelated-series?chapters=9">9</a><a href="/en/series/worn-and-torn-newbie?chapters=2">2</a>`)
		case r.URL.Path == "/en/series/worn-and-torn-newbie" && r.URL.Query().Get("chapters") == "2":
			_, _ = fmt.Fprint(w, `<a data-koma-chapter-navigation="document" href="/en/read/worn-and-torn-newbie/chapter-2">Chapter 2</a><a href="/en/series/worn-and-torn-newbie?chapters=3">3</a>`)
		case r.URL.Path == "/en/series/worn-and-torn-newbie" && r.URL.Query().Get("chapters") == "3":
			_, _ = fmt.Fprint(w, `<a data-koma-chapter-navigation="document" href="/en/read/worn-and-torn-newbie/chapter-1">Chapter 1</a>`)
		case r.URL.Path == "/en/read/worn-and-torn-newbie/chapter-3":
			_, _ = fmt.Fprint(w, `<img src="/logo.webp"><figure class="reader-media-page"><picture><img src="https://media.komascans.com/chapter-3/page-1.webp"></picture></figure><figure class="reader-media-page"><img src="https://media.komascans.com/chapter-3/page-2.webp"></figure>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	bookmark := model.Bookmark{
		Connector: "asurascans",
		MangaID:   "https://www.asurascans.com/comics/worn-and-torn-newbie/",
		Title:     "Worn and Torn Newbie",
	}
	client := &http.Client{Transport: testHTTPHostRewrite{host: "komascans.com", target: server.URL, base: http.DefaultTransport}}
	chapters, err := asuraChapters(context.Background(), client, server.URL, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 {
		t.Fatalf("chapters = %+v, want all three paginated KOMA chapters", chapters)
	}
	if chapters[0].ID != "https://asurascans.com/comics/worn-and-torn-newbie-ce13e3a9/chapter/3" || chapters[0].Title != "Chapter 3" {
		t.Fatalf("chapter 1 = %+v, want stable Asura chapter ID and KOMA title", chapters[0])
	}
	if chapters[1].ID != "https://asurascans.com/comics/worn-and-torn-newbie-ce13e3a9/chapter/2" || chapters[2].ID != "https://asurascans.com/comics/worn-and-torn-newbie-ce13e3a9/chapter/1" {
		t.Fatalf("chapter IDs = %+v", []string{chapters[0].ID, chapters[1].ID, chapters[2].ID})
	}

	pages, err := asuraPages(context.Background(), client, server.URL, chapters[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://media.komascans.com/chapter-3/page-1.webp" || pages[0].Referer != "https://komascans.com/en/read/worn-and-torn-newbie/chapter-3" {
		t.Fatalf("fallback pages = %+v", pages)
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
