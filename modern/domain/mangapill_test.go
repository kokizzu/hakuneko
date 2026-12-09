package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaPillBookmarkURL(t *testing.T) {
	for _, input := range []string{
		"https://mangapill.com/manga/6596/hiiragi-san-chi-no-kyuuketsu-jijou",
		"https://www.mangapill.com/manga/6596/hiiragi-san-chi-no-kyuuketsu-jijou",
	} {
		bookmark, err := BookmarkFromURL(input)
		if err != nil {
			t.Fatal(err)
		}
		if bookmark.Connector != "mangapill" || bookmark.MangaID != "https://mangapill.com/manga/6596/hiiragi-san-chi-no-kyuuketsu-jijou" {
			t.Fatalf("BookmarkFromURL(%q) = %+v", input, bookmark)
		}
	}
}

func TestMangaPillListsChaptersAndUsesChapterURLAsReferer(t *testing.T) {
	const mangaPath = "/manga/6596/example-title"
	var requestedChapter string
	var expectedBase string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case mangaPath:
			_, _ = fmt.Fprint(w, `<html><head><title>Example Manga</title></head><body><a href="/chapters/6596-10003000/example-title-chapter-3">Chapter 3</a><a href="/chapters/6596-10002000/example-title-chapter-2">Chapter 2</a><a href="/chapters/6596-10001000/example-title-chapter-1">Chapter 1</a></body></html>`)
		case "/chapters/6596-10001000/example-title-chapter-1":
			requestedChapter = r.URL.Path
			if r.Header.Get("Referer") != expectedBase {
				t.Errorf("chapter page Referer = %q", r.Header.Get("Referer"))
			}
			_, _ = fmt.Fprint(w, `<html><body><img class="js-page" data-src="https://cdn.example/1.jpeg"><img class="js-page" data-src="https://cdn.example/2.jpeg"><img src="https://cdn.example/ad.jpeg"></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	expectedBase = server.URL

	connector := siteConnector{id: "mangapill", base: server.URL, kind: "mangapill", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangapill", MangaID: server.URL + mangaPath, Title: "Example Manga"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 || chapters[0].Title != "Chapter 3" || chapters[2].Title != "Chapter 1" || chapters[2].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	if chapters[2].ID != server.URL+"/chapters/6596-10001000/example-title-chapter-1" {
		t.Fatalf("chapter 1 URL = %q", chapters[2].ID)
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[2])
	if err != nil {
		t.Fatal(err)
	}
	if requestedChapter != "/chapters/6596-10001000/example-title-chapter-1" {
		t.Fatalf("requested chapter path = %q", requestedChapter)
	}
	if len(pages) != 2 {
		t.Fatalf("pages = %+v", pages)
	}
	for index, page := range pages {
		if page.URL != fmt.Sprintf("https://cdn.example/%d.jpeg", index+1) || page.Referer != chapters[2].ID {
			t.Errorf("page %d = %+v", index, page)
		}
	}
}

func TestMangaPillCatalogSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.URL.Query().Get("q") != "Example title" {
			t.Errorf("search request = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		_, _ = fmt.Fprint(w, `<html><body><a href="/manga/6596/example-title">Example Title</a><a href="/manga/7000/another-title">Another Title</a></body></html>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "mangapill", base: server.URL, kind: "mangapill", defaultLanguage: "en"}
	items, err := connector.SearchManga(context.Background(), server.Client(), "Example title")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].URL != server.URL+"/manga/7000/another-title" || items[1].URL != server.URL+"/manga/6596/example-title" {
		t.Fatalf("catalog items = %+v", items)
	}
	for _, item := range items {
		parsed, err := url.Parse(item.URL)
		if err != nil || parsed.Host != server.Listener.Addr().String() {
			t.Errorf("catalog URL %q is not canonical to the fixture: %v", item.URL, err)
		}
	}

	var found bool
	for _, source := range AvailableSources() {
		if source.ID == "mangapill" {
			found = source.Searchable && source.URL == "https://mangapill.com"
		}
	}
	if !found {
		t.Fatal("MangaPill is not listed as a searchable source")
	}
}
