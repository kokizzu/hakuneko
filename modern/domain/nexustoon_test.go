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

func TestNexusToonListsChaptersAndReaderImages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/comic/elf-who-likes-to-be-humiliated/":
			_, _ = fmt.Fprint(w, `<html><div><h1>Elf Who Likes To Be Humiliated</h1>
				<div class="flex flex-wrap"><a href="/?genre=Romance">Romance</a><a href="/?genre=Drama">Drama</a></div></div>
				<a class="chapter-row" href="/read/elf-who-likes-to-be-humiliated/chapter-92.5/" data-slug="chapter-92.5" data-num="92.5"><span class="truncate">Chapter 92.5</span></a>
				<a class="chapter-row" href="/read/elf-who-likes-to-be-humiliated/chapter-1/" data-slug="chapter-1" data-num="1"><span class="truncate">Chapter 1</span></a></html>`)
		case "/read/elf-who-likes-to-be-humiliated/chapter-1/":
			wantReferer := server.URL + "/read/elf-who-likes-to-be-humiliated/chapter-1/"
			if r.Header.Get("Referer") != wantReferer {
				t.Errorf("chapter page Referer = %q, want %q", r.Header.Get("Referer"), wantReferer)
			}
			_, _ = fmt.Fprint(w, `<html><img class="nx-manga-page" src="https://cdn.example/1.webp">
				<img class="nx-manga-page" data-src="https://cdn.example/2.webp" src="/placeholder.webp">
				<img src="https://cdn.example/cover.webp"></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "nexustoon", base: server.URL, kind: "nexustoon", defaultLanguage: "en"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{
		Connector: "nexustoon", MangaID: server.URL + "/comic/elf-who-likes-to-be-humiliated/", Title: "Elf Who Likes To Be Humiliated",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 {
		t.Fatalf("chapters = %+v, want both listed entries", chapters)
	}
	if chapters[0].Title != "Chapter 92.5" || chapters[0].Language != "en" || chapters[0].MangaTitle != "Elf Who Likes To Be Humiliated" {
		t.Fatalf("chapter metadata = %+v", chapters[0])
	}
	if !reflect.DeepEqual(chapters[0].MangaTags, []string{"Drama", "Romance"}) {
		t.Fatalf("manga tags = %v", chapters[0].MangaTags)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[1])
	if err != nil {
		t.Fatal(err)
	}
	wantPages := []Page{
		{URL: "https://cdn.example/1.webp", Referer: server.URL + "/read/elf-who-likes-to-be-humiliated/chapter-1/"},
		{URL: "https://cdn.example/2.webp", Referer: server.URL + "/read/elf-who-likes-to-be-humiliated/chapter-1/"},
	}
	if !reflect.DeepEqual(pages, wantPages) {
		t.Fatalf("pages = %+v, want %+v", pages, wantPages)
	}
}

func TestNexusToonCatalogSearchMatchesTitleAndAlternateNames(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/data/comics.json" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Referer") != server.URL {
			t.Errorf("dataset Referer = %q, want %q", r.Header.Get("Referer"), server.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `[
			{"slug":"elf-who-likes-to-be-humiliated","title":"Elf Who Likes To Be Humiliated","altTitles":["Revile Elf"],"author":["Sa-Yook Siljang","Translator"]},
			{"slug":"another-series","title":"Another Series","altTitles":[],"author":"Elsewhere"}
		]`)
	}))
	defer server.Close()

	connector := siteConnector{id: "nexustoon", base: server.URL, kind: "nexustoon"}
	got, err := connector.SearchManga(context.Background(), server.Client(), "elf revile")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{{
		ID: server.URL + "/comic/elf-who-likes-to-be-humiliated/", Title: "Elf Who Likes To Be Humiliated", URL: server.URL + "/comic/elf-who-likes-to-be-humiliated/",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog results = %+v, want %+v", got, want)
	}
	authorMatches, err := connector.SearchManga(context.Background(), server.Client(), "siljang")
	if err != nil {
		t.Fatal(err)
	}
	if len(authorMatches) != 1 || authorMatches[0].Title != "Elf Who Likes To Be Humiliated" {
		t.Fatalf("author search results = %+v, want the matching series", authorMatches)
	}
}
