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

func TestOceComicCatalogSearchUsesPostAndReturnsSeries(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/" {
			t.Errorf("search request = %s %s; want POST /", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Referer"); got != server.URL+"/" {
			t.Errorf("search Referer = %q", got)
		}
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/x-www-form-urlencoded") {
			t.Errorf("search Content-Type = %q", got)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse search form: %v", err)
		}
		if got := r.Form.Get("q"); got != "A Game Of Thrones" {
			t.Errorf("search query = %q", got)
		}
		_, _ = fmt.Fprint(w, `<html><body>
			<div class="item"><figure><a href="/comic/154856/a-game-of-thrones"><img alt="A Game Of Thrones"></a></figure><h2><a href="/comic/154856/a-game-of-thrones" title="A Game Of Thrones">A Game Of Thrones</a></h2></div>
			<div class="item"><figure><a href="/comic/154856/2#1"><img alt="Issue #2"></a></figure></div>
			<div class="item"><figure><a href="https://outside.example/comic/42/other"><img alt="Outside result"></a></figure></div>
		</body></html>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "ocecomic", base: server.URL, kind: "ocecomic", defaultLanguage: "en"}
	results, err := connector.SearchManga(context.Background(), server.Client(), " A Game Of Thrones ")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Title != "A Game Of Thrones" || results[0].URL != server.URL+"/comic/154856/a-game-of-thrones" {
		t.Fatalf("search results = %+v", results)
	}
}

func TestOceComicListsIssuesNumericallyAndPagesInDocumentOrder(t *testing.T) {
	const seriesPath = "/comic/154856/a-game-of-thrones"
	const issuePath = "/comic/154856/2"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case seriesPath:
			_, _ = fmt.Fprint(w, `<html><head><title>A Game Of Thrones | OceComic</title></head><body>
				<h1>A Game Of Thrones</h1>
				<ul><li><a class="issue-link" href="/comic/154856/10#1">Issue #10</a></li>
				<li><a class="issue-link" href="/comic/154856/2#1">Issue #2</a></li>
				<li><a class="issue-link" href="https://outside.example/comic/154856/3">Issue #3</a></li></ul>
			</body></html>`)
		case issuePath:
			_, _ = fmt.Fprint(w, `<html><body><main id="Comic"><div class="pages"><div class="page issue">
				<figure><img src="https://images.example/page-1.jpg"></figure>
				<figure><img src="https://images.example/page-2.jpg"></figure>
				</div></div>
				<img src="https://images.example/cover.jpg">
			</body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "ocecomic", base: server.URL, kind: "ocecomic", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "ocecomic", MangaID: server.URL + seriesPath, Title: "A Game Of Thrones"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Issue #2" || chapters[1].Title != "Issue #10" {
		t.Fatalf("chapters = %+v; want numeric issue order", chapters)
	}
	if chapters[0].ID != server.URL+issuePath || chapters[0].Language != "en" {
		t.Fatalf("chapter = %+v", chapters[0])
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://images.example/page-1.jpg" || pages[1].URL != "https://images.example/page-2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
	if pages[0].Referer != chapters[0].ID || pages[1].Referer != chapters[0].ID {
		t.Fatalf("page referers = %+v; want issue URL %q", pages, chapters[0].ID)
	}
}
