package domain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestZazaMangaConnectorReadsChaptersAndPages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/manga/loner-life-in-another-world":
			_, _ = w.Write([]byte(`<div class="wp-manga-chapter"><a href="/manga/loner-life-in-another-world/chapter-57-1">Chapter 57.1</a></div><div class="wp-manga-chapter"><a href="/manga/loner-life-in-another-world/chapter-56-1">Chapter 56.1</a></div>`))
		case "/manga/loner-life-in-another-world/chapter-56-1":
			if r.URL.Query().Get("style") != "list" {
				http.Error(w, "expected list style", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`<div class="reading-content"><img src="https://img.example/banner.png"><div class="page-break"><img class="wp-manga-chapter-img" src="https://img.example/chapter-56-1/0.webp"></div><div class="page-break"><img class="wp-manga-chapter-img" src="https://img.example/chapter-56-1/1.webp"></div></div>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	registered, ok := NewConnectors()["zazamanga"]
	if !ok {
		t.Fatal("ZazaManga connector is not registered")
	}
	connector, ok := registered.(siteConnector)
	if !ok {
		t.Fatalf("ZazaManga connector type = %T; want siteConnector", registered)
	}
	connector.base = server.URL
	bookmark := model.Bookmark{
		Connector: "zazamanga",
		MangaID:   server.URL + "/manga/loner-life-in-another-world",
		Title:     "Loner Life in Another World",
	}

	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 57.1" || chapters[1].Title != "Chapter 56.1" {
		t.Fatalf("chapters = %+v; want 57.1 and 56.1", chapters)
	}
	if chapters[0].Language != "en" || chapters[1].Language != "en" {
		t.Fatalf("chapter languages = %q and %q; want English", chapters[0].Language, chapters[1].Language)
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://img.example/chapter-56-1/0.webp" || pages[1].URL != "https://img.example/chapter-56-1/1.webp" {
		t.Fatalf("pages = %+v; want both page image URLs", pages)
	}
	if pages[0].Referer != server.URL+"/" || pages[1].Referer != server.URL+"/" {
		t.Fatalf("page referrers = %q and %q; want the source origin", pages[0].Referer, pages[1].Referer)
	}
}
