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

func TestComizyListsChaptersAndPagesFromNextData(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/series-slug":
			fmt.Fprint(w, comizyTestHTML(`{"props":{"pageProps":{"initialManga":{"name":"Example Series","chapters":[{"name":"Chapter 16","slug":"chapter-16","url":"/series-slug/chapter-16"},{"name":"Chapter 15.5","slug":"chapter-15-5","url":"/series-slug/chapter-15-5"},{"name":"Chapter 15","slug":"chapter-15","url":"/series-slug/chapter-15"},{"name":"Extra.20.5","slug":"extra-20-5","url":"/series-slug/extra-20-5"},{"name":"Vol.4 afterword.20.6","slug":"vol-4-afterword-20-6","url":"/series-slug/vol-4-afterword-20-6"}]}}}}`))
		case "/series-slug/chapter-15-5":
			fmt.Fprint(w, comizyTestHTML(`{"props":{"pageProps":{"initialChapter":{"pages":[{"url":"/image-01.webp","width":1200,"height":1800},{"url":"https://dx.cmzcdnb.site/e/page-02.webp","width":1200,"height":1800},{"url":"https://attacker.invalid/steal.webp"}]}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	registered, ok := NewConnectors()["comizy"]
	if !ok {
		t.Fatal("Comizy connector is not registered")
	}
	connector := registered.(comizyConnector)
	connector.base = server.URL
	bookmark := model.Bookmark{Connector: "comizy", MangaID: server.URL + "/series-slug", Title: "Example Series"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 5 {
		t.Fatalf("chapter count = %d; want all 5 chapter, extra, and afterword entries: %+v", len(chapters), chapters)
	}
	var target Chapter
	for _, chapter := range chapters {
		if chapter.Title == "Chapter 15.5" {
			target = chapter
		}
	}
	if target.ID != server.URL+"/series-slug/chapter-15-5" || target.Language != "en" || target.MangaTitle != "Example Series" {
		t.Fatalf("chapter 15.5 = %+v; want canonical chapter URL, English, and series title", target)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), target)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("page count = %d; want the two safe image URLs: %+v", len(pages), pages)
	}
	if pages[0].URL != server.URL+"/image-01.webp" || pages[0].Referer != target.ID {
		t.Errorf("first page = %+v; want same-host URL with chapter referer", pages[0])
	}
	if pages[1].URL != "https://dx.cmzcdnb.site/e/page-02.webp" || pages[1].Referer != target.ID {
		t.Errorf("second page = %+v; want Comizy CDN URL with chapter referer", pages[1])
	}
}

func TestComizyChapterListRejectsUnrelatedChapterURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, comizyTestHTML(`{"props":{"pageProps":{"initialManga":{"title":"Example Series","chapters":[{"name":"Chapter 1","url":"https://evil.invalid/other/chapter-1"},{"name":"Chapter 2","url":"/another-series/chapter-2"},{"name":"Chapter 3","url":"/series-slug/chapter-3"}]}}}}`))
	}))
	defer server.Close()
	registered, ok := NewConnectors()["comizy"]
	if !ok {
		t.Fatal("Comizy connector is not registered")
	}
	connector := registered.(comizyConnector)
	connector.base = server.URL
	chapters, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{Connector: "comizy", MangaID: server.URL + "/series-slug", Title: "Example Series"})
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "Chapter 3" {
		t.Fatalf("chapters = %+v; want only the same-series chapter", chapters)
	}
}

func TestComizyRejectsUnsupportedChapterURL(t *testing.T) {
	connector, ok := NewConnectors()["comizy"]
	if !ok {
		t.Fatal("Comizy connector is not registered")
	}
	_, err := connector.ListPages(context.Background(), http.DefaultClient, Chapter{ID: "https://evil.invalid/series/chapter-1"})
	if err == nil || !strings.Contains(err.Error(), "Comizy") {
		t.Fatalf("ListPages error = %v; want a Comizy URL validation error", err)
	}
}

func comizyTestHTML(payload string) string {
	return `<html><body><script id="__NEXT_DATA__" type="application/json">` + payload + `</script></body></html>`
}
