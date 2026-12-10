package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestKomikCastCatalogSearchUsesCurrentCatalogAndOnlyComicCards(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/index.php" || r.URL.Query().Get("page") != "catalog" || r.URL.Query().Get("q") != "Solo Leveling" {
			t.Errorf("search request = %s %s, want KomikCast catalog search", r.Method, r.URL.String())
		}
		if r.Header.Get("Referer") != server.URL {
			t.Errorf("search Referer = %q, want %q", r.Header.Get("Referer"), server.URL)
		}
		_, _ = fmt.Fprint(w, `<main class="explore-grid">
			<article class="explore-card" data-comic-id="10"><a class="explore-cover" href="/index.php?comic=solo-leveling"><img alt="cover"></a><h2><a href="/index.php?comic=solo-leveling">Solo Leveling</a></h2></article>
			<article class="explore-card" data-comic-id="11"><h2><a href="/index.php?comic=solo-leveling-ragnarok">Solo Leveling: Ragnarok</a></h2></article>
			<article class="explore-card"><h2><a href="https://outside.example/index.php?comic=bad">External</a></h2></article>
			<a href="/index.php?chapter=10">Chapter result</a>
		</main>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "komikcast", base: server.URL, kind: "mangastream", defaultLanguage: "id"}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Solo Leveling ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{
		{ID: server.URL + "/index.php?comic=solo-leveling", Title: "Solo Leveling", URL: server.URL + "/index.php?comic=solo-leveling"},
		{ID: server.URL + "/index.php?comic=solo-leveling-ragnarok", Title: "Solo Leveling: Ragnarok", URL: server.URL + "/index.php?comic=solo-leveling-ragnarok"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog results = %+v, want %+v", got, want)
	}
}

func TestKomikCastBookmarkURLsAndCatalogAvailability(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://v2.komikcast.ac/index.php?comic=solo-leveling")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "komikcast" || bookmark.Title != "solo leveling" || bookmark.MangaID != "https://v2.komikcast.ac/index.php?comic=solo-leveling" {
		t.Fatalf("current KomikCast bookmark = %+v", bookmark)
	}
	legacy, err := BookmarkFromURL("https://komikcast.mom/komik/absolute-necromancer/")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Connector != "komikcast" || legacy.MangaID != "https://komikcast.mom/komik/absolute-necromancer/" {
		t.Fatalf("legacy KomikCast bookmark changed: %+v", legacy)
	}
	if _, err := BookmarkFromURL("https://v2.komikcast.ac/index.php?page=catalog"); err == nil {
		t.Fatal("catalog page should not be accepted as a title bookmark")
	}

	var found bool
	for _, source := range AvailableSources() {
		if source.ID != "komikcast" {
			continue
		}
		found = true
		if source.Name != "KomikCast" || source.URL != "https://v2.komikcast.ac" || !source.Searchable {
			t.Fatalf("KomikCast source descriptor = %+v", source)
		}
	}
	if !found {
		t.Fatal("KomikCast missing from indexed sources")
	}
}

func TestKomikCastListsAscendingChaptersWithTagsAndReaderPages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("comic") {
		case "fighting-is-too-easy":
			if r.URL.Path != "/index.php" {
				t.Errorf("title path = %q, want /index.php", r.URL.Path)
			}
			_, _ = fmt.Fprint(w, `<html><h1>Fighting Is Too Easy</h1><div class="genres"><a href="/index.php?page=catalog&amp;genre=Action">Action</a><a href="/index.php?page=catalog&amp;genre=Comedy">Comedy</a></div>
				<a class="chapter-row" data-number="10" href="/index.php?chapter=10">Chapter 10</a>
				<a class="chapter-row" data-number="2" href="/index.php?chapter=2">Chapter 2</a></html>`)
		case "":
			if r.URL.Query().Get("chapter") == "2" {
				if r.Header.Get("Referer") != server.URL+"/index.php?chapter=2" {
					t.Errorf("chapter Referer = %q", r.Header.Get("Referer"))
				}
				_, _ = fmt.Fprint(w, `<div class="reading-pages"><img data-page="1" data-reader-src="/image.php?id=101&amp;proxy=1"><noscript><img src="/image.php?id=101&amp;proxy=1"></noscript><img data-page="2" data-source-src="https://images.example/2.webp"></div><img data-page="3" src="/outside-ad.jpg">`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected comic query %q", r.URL.Query().Get("comic"))
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "komikcast", base: server.URL, kind: "mangastream", defaultLanguage: "id"}
	bookmark := model.Bookmark{Connector: "komikcast", MangaID: server.URL + "/index.php?comic=fighting-is-too-easy", Title: "Fighting Is Too Easy"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 2" || chapters[1].Title != "Chapter 10" {
		t.Fatalf("chapters = %+v, want ascending Chapter 2 and Chapter 10", chapters)
	}
	for _, chapter := range chapters {
		if chapter.Language != "id" || chapter.MangaTitle != "Fighting Is Too Easy" || !reflect.DeepEqual(chapter.MangaTags, []string{"Action", "Comedy"}) {
			t.Fatalf("chapter metadata = %+v", chapter)
		}
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	wantPages := []Page{
		{URL: server.URL + "/image.php?id=101&proxy=1", Referer: server.URL + "/index.php?chapter=2"},
		{URL: "https://images.example/2.webp", Referer: server.URL + "/index.php?chapter=2"},
	}
	if !reflect.DeepEqual(pages, wantPages) {
		t.Fatalf("reader pages = %+v, want %+v", pages, wantPages)
	}
}
