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

func TestMangaKBookmarkAndCatalogSearch(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://mangak.io/titles/Abc12345-alpha-story")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "mangak" || bookmark.MangaID != "https://mangak.io/titles/Abc12345-alpha-story" || bookmark.Title != "alpha story" {
		t.Fatalf("BookmarkFromURL() = %+v", bookmark)
	}

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.URL.Query().Get("q") != "Alpha & Story" {
			t.Errorf("search request = %s, want /search?q=Alpha+%%26+Story", r.URL.String())
		}
		if r.Header.Get("Referer") != server.URL {
			t.Errorf("Referer = %q, want %q", r.Header.Get("Referer"), server.URL)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, mangakNextDataHTML(`{"props":{"pageProps":{"ssrItems":[
			{"id":"Xyz98765","url":"/titles/Xyz98765-alpha-story-special","name":"Alpha Story Special"},
			{"id":"Abc12345","url":"/titles/Abc12345-alpha-story","name":"Alpha Story"},
			{"id":"Abc12345","url":"/titles/Abc12345-alpha-story","name":"Duplicate"},
			{"id":"bad","url":"https://outside.example/titles/bad","name":"External"},
			{"id":"missing","url":"/chapter/123","name":"Not a title"}
		]}}}`))
	}))
	defer server.Close()

	connector := siteConnector{id: "mangak", base: server.URL, kind: "mangak", defaultLanguage: "en"}
	results, err := connector.SearchManga(context.Background(), server.Client(), " Alpha & Story ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{
		{ID: server.URL + "/titles/Xyz98765-alpha-story-special", Title: "Alpha Story Special", URL: server.URL + "/titles/Xyz98765-alpha-story-special"},
		{ID: server.URL + "/titles/Abc12345-alpha-story", Title: "Alpha Story", URL: server.URL + "/titles/Abc12345-alpha-story"},
	}
	if !reflect.DeepEqual(results, want) {
		t.Fatalf("catalog results = %+v, want %+v", results, want)
	}
	if !supportsCatalogSearch(NewConnectors()["mangak"]) {
		t.Fatal("MangaK should advertise catalog search")
	}
}

func TestMangaKListChaptersUsesFullAPIAndAttachesTitleTags(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/titles/Abc12345-alpha-story":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, mangakNextDataHTML(`{"props":{"pageProps":{"siteConfig":{"apiUrl":"`+server.URL+`"},"initialManga":{
				"id":"Abc12345","name":"Alpha Story","cv":77,
				"stats":{"chaptersCount":3},"chapters":[{"id":"newest","url":"/titles/Abc12345-alpha-story/newest-chapter-3","name":"Chapter 3"}],
				"genres":[{"name":"Action"}],"tags":[{"name":"Reincarnation"}],"themes":[{"name":"Fantasy"}]
			}}}}`))
		case "/titles/Abc12345/chapters":
			if r.URL.Query().Get("cv") != "77" {
				t.Errorf("chapter API query = %s, want cv=77", r.URL.RawQuery)
			}
			if got, want := r.Header.Get("Referer"), server.URL+"/titles/Abc12345-alpha-story"; got != want {
				t.Errorf("chapter API Referer = %q, want %q", got, want)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"success":true,"data":{"chapters":[
				{"id":"c3","url":"/titles/Abc12345-alpha-story/c3-chapter-3","name":"Chapter 3"},
				{"id":"c2","url":"/titles/Abc12345-alpha-story/c2-chapter-2","name":"Chapter 2"},
				{"id":"c1","url":"/titles/Abc12345-alpha-story/c1-chapter-1","name":"Chapter 1"}
			]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "mangak", base: server.URL, kind: "mangak", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangak", MangaID: server.URL + "/titles/Abc12345-alpha-story", Title: "old fallback title"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 {
		t.Fatalf("ListChapters() returned %d chapters, want all 3", len(chapters))
	}
	for index, want := range []string{"Chapter 3", "Chapter 2", "Chapter 1"} {
		if chapters[index].Title != want {
			t.Errorf("chapters[%d].Title = %q, want %q", index, chapters[index].Title, want)
		}
		if chapters[index].MangaTitle != "Alpha Story" {
			t.Errorf("chapters[%d].MangaTitle = %q", index, chapters[index].MangaTitle)
		}
		if !reflect.DeepEqual(chapters[index].MangaTags, []string{"Action", "Fantasy", "Reincarnation"}) {
			t.Errorf("chapters[%d].MangaTags = %v", index, chapters[index].MangaTags)
		}
		if chapters[index].Language != "en" {
			t.Errorf("chapters[%d].Language = %q, want en", index, chapters[index].Language)
		}
	}
}

func TestMangaKListPagesUsesSSRImagesAndChapterReferer(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/titles/Abc12345-alpha-story/c1-chapter-1" {
			http.NotFound(w, r)
			return
		}
		if got, want := r.Header.Get("Referer"), server.URL; got != want {
			t.Errorf("chapter page Referer = %q, want %q", got, want)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, mangakNextDataHTML(`{"props":{"pageProps":{"initialChapter":{"images":[
			"https://cdn.example/page-1.webp","https://cdn.example/page-2.webp"
		]}}}}`))
	}))
	defer server.Close()

	connector := siteConnector{id: "mangak", base: server.URL, kind: "mangak"}
	chapterURL := server.URL + "/titles/Abc12345-alpha-story/c1-chapter-1"
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: chapterURL})
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{
		{URL: "https://cdn.example/page-1.webp", Referer: chapterURL},
		{URL: "https://cdn.example/page-2.webp", Referer: chapterURL},
	}
	if !reflect.DeepEqual(pages, want) {
		t.Fatalf("ListPages() = %+v, want %+v", pages, want)
	}
}

func TestMangaKListPagesUsesCurrentSSRPageObjects(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/titles/Abc12345-alpha-story/c2-1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, mangakNextDataHTML(`{"props":{"pageProps":{"initialChapter":{"pages":[
			{"url":"https://cdn.example/page-1.webp","width":1114,"height":1500},
			{"url":"https://cdn.example/page-2.webp","width":1114,"height":100}
		]}}}}`))
	}))
	defer server.Close()

	connector := siteConnector{id: "mangak", base: server.URL, kind: "mangak"}
	chapterURL := server.URL + "/titles/Abc12345-alpha-story/c2-1"
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: chapterURL})
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{
		{URL: "https://cdn.example/page-1.webp", Referer: chapterURL},
		{URL: "https://cdn.example/page-2.webp", Referer: chapterURL},
	}
	if !reflect.DeepEqual(pages, want) {
		t.Fatalf("ListPages() = %+v, want %+v", pages, want)
	}
}

func TestMangaKDoesNotSilentlyUseTruncatedEmbeddedChapterList(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/titles/Abc12345-alpha-story" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, mangakNextDataHTML(`{"props":{"pageProps":{"siteConfig":{"apiUrl":"`+server.URL+`"},"initialManga":{
				"id":"Abc12345","name":"Alpha Story","cv":77,"stats":{"chaptersCount":270},
				"chapters":[{"id":"c1","url":"/titles/Abc12345-alpha-story/c1-chapter-1","name":"Chapter 1"}]
			}}}}`))
			return
		}
		if r.URL.Path == "/titles/Abc12345/chapters" {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	connector := siteConnector{id: "mangak", base: server.URL, kind: "mangak", defaultLanguage: "en"}
	_, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{
		Connector: "mangak", MangaID: server.URL + "/titles/Abc12345-alpha-story", Title: "Alpha Story",
	})
	if err == nil {
		t.Fatal("ListChapters() silently fell back to the truncated embedded list")
	}
}

func mangakNextDataHTML(json string) string {
	return `<html><body><script id="__NEXT_DATA__" type="application/json">` + json + `</script></body></html>`
}
