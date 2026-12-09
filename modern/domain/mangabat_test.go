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

func TestMangaBatUsesChapterAPIAndReaderContainer(t *testing.T) {
	const mangaPath = "/manga/example"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case mangaPath:
			_, _ = fmt.Fprint(w, `<html><head><title>Example</title></head><body><div id="chapter-list-container" data-comic-slug="example" data-api-url="/api/manga/__SLUG__/chapters" data-chapter-url-template="/manga/__MANGA__/__CHAPTER__"></div></body></html>`)
		case "/api/manga/example/chapters":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"success":true,"data":{"chapters":[{"chapter_name":"Chapter 2","chapter_slug":"chapter-2","chapter_num":2},{"chapter_name":"Chapter 1","chapter_slug":"chapter-1","chapter_num":1}]}}`)
		case mangaPath + "/chapter-2":
			_, _ = fmt.Fprint(w, `<html><body><div class="container-chapter-reader"><img src="/pages/1.webp"><img data-src="//cdn.example/pages/2.webp"></div><img src="/ad.webp"></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "mangabat", base: server.URL, kind: "mangabat", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangabat", MangaID: server.URL + mangaPath, Title: "Example"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 2" || chapters[1].Title != "Chapter 1" {
		t.Fatalf("chapters = %+v", chapters)
	}
	if chapters[0].ID != server.URL+mangaPath+"/chapter-2" || chapters[0].Language != "en" {
		t.Fatalf("first chapter = %+v", chapters[0])
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != server.URL+"/pages/1.webp" || pages[1].URL != "http://cdn.example/pages/2.webp" {
		t.Fatalf("pages = %+v", pages)
	}
	if pages[0].Referer != chapters[0].ID || pages[1].Referer != chapters[0].ID {
		t.Fatalf("page referers = %+v", pages)
	}
}

func TestMangaBatPaginatesChapterAPI(t *testing.T) {
	const mangaPath = "/manga/example"
	var requestedOffsets []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case mangaPath:
			_, _ = fmt.Fprint(w, `<html><body><div id="chapter-list-container" data-comic-slug="example" data-api-url="/api/manga/__SLUG__/chapters" data-chapter-url-template="/manga/__MANGA__/__CHAPTER__"></div></body></html>`)
		case "/api/manga/example/chapters":
			requestedOffsets = append(requestedOffsets, r.URL.Query().Get("offset"))
			if r.URL.Query().Get("limit") != "100" {
				t.Errorf("chapter API limit = %q, want 100", r.URL.Query().Get("limit"))
			}
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Query().Get("offset") {
			case "", "0":
				_, _ = fmt.Fprint(w, `{"success":true,"data":{"chapters":[{"chapter_name":"Chapter 3","chapter_slug":"chapter-3"},{"chapter_name":"Chapter 2","chapter_slug":"chapter-2"}],"pagination":{"total":3,"limit":2,"offset":0,"has_more":true}}}`)
			case "2":
				_, _ = fmt.Fprint(w, `{"success":true,"data":{"chapters":[{"chapter_name":"Chapter 1","chapter_slug":"chapter-1"}],"pagination":{"total":3,"limit":2,"offset":2,"has_more":false}}}`)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "mangabat", base: server.URL, kind: "mangabat", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangabat", MangaID: server.URL + mangaPath, Title: "Example"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 {
		t.Fatalf("chapter count = %d, want 3: %+v", len(chapters), chapters)
	}
	if strings.Join(requestedOffsets, ",") != "0,2" {
		t.Fatalf("chapter API offsets = %v, want [0 2]", requestedOffsets)
	}
}
