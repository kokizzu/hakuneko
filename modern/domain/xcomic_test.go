package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestXcomicConnectorListsChaptersAndEmbeddedImageURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/source/test-series":
			_, _ = fmt.Fprint(w, `<meta property="og:title" content="Test Series :: COMIK.TO">
<a href="/chapter/chapter-75">Chapter 75</a>
<a href="/chapter/chapter-74-5">Chapter 74.5</a>
<a href="/source/other-series">Unrelated</a>`)
		case "/chapter/chapter-74-5":
			_, _ = fmt.Fprint(w, `<script>window.chapter = {"imageUrls":["https://i01.img00.org/_f/page/1.webp","https://i00.img01.org/_f/page/2.webp"]};</script>
<img src="https://xcomic.net/logo.webp" alt="logo">`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector, ok := NewConnectors()["xcomic"].(siteConnector)
	if !ok {
		t.Fatal("xcomic connector is not a site connector")
	}
	connector.base = server.URL
	bookmark := model.Bookmark{Connector: "xcomic", MangaID: server.URL + "/source/test-series", Title: "Test Series"}
	chapters, err := connector.ListChapters(context.Background(), http.DefaultClient, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[1].Title != "Chapter 74.5" {
		t.Fatalf("chapters = %+v, want two chapters including 74.5", chapters)
	}
	if chapters[0].MangaTitle != "Test Series" {
		t.Fatalf("manga title = %q, want Test Series", chapters[0].MangaTitle)
	}

	pages, err := connector.ListPages(context.Background(), http.DefaultClient, chapters[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("pages = %+v, want two reader images", pages)
	}
	if pages[0].URL != "https://i01.img00.org/_f/page/1.webp" || pages[1].URL != "https://i00.img01.org/_f/page/2.webp" {
		t.Fatalf("pages = %+v, want ordered imageUrls", pages)
	}
	for _, page := range pages {
		if page.Referer != chapters[1].ID {
			t.Errorf("page referer = %q, want %q", page.Referer, chapters[1].ID)
		}
	}
}

func TestBookmarkFromXcomicSourceURL(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://xcomic.net/source/26k5bq")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "xcomic" || bookmark.MangaID != "https://xcomic.net/source/26k5bq" {
		t.Fatalf("bookmark = %+v", bookmark)
	}
}

func TestXcomicMeConnectorUsesSourceAndChapterPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/source/test-series":
			_, _ = fmt.Fprint(w, `<meta property="og:title" content="Test Series :: XCOMIC.ME">
<a href="/chapter/chapter-2">Chapter 2</a>
<a href="/chapter/chapter-1">Chapter 1</a>`)
		case "/chapter/chapter-1":
			_, _ = fmt.Fprint(w, `<script>const pages = ["https://i01.img00.org/_f/page/1.webp"];</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector, ok := NewConnectors()["xcomicme"].(siteConnector)
	if !ok {
		t.Fatal("xcomic.me connector is not registered as a site connector")
	}
	if connector.base != "https://xcomic.me" || connector.kind != "xcomic" {
		t.Fatalf("xcomic.me connector = %+v, want xcomic parser at https://xcomic.me", connector)
	}
	connector.base = server.URL
	bookmark := model.Bookmark{Connector: "xcomicme", MangaID: server.URL + "/source/test-series", Title: "Test Series"}
	chapters, err := connector.ListChapters(context.Background(), http.DefaultClient, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 2" || chapters[0].MangaTitle != "Test Series" {
		t.Fatalf("chapters = %+v, want the two source chapters with parsed title", chapters)
	}
	pages, err := connector.ListPages(context.Background(), http.DefaultClient, chapters[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != "https://i01.img00.org/_f/page/1.webp" {
		t.Fatalf("pages = %+v, want the embedded XComic image", pages)
	}
}

func TestXcomicMeConnectorUsesCurrentTitleAndChapterPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/title/test-series":
			_, _ = fmt.Fprint(w, `<meta property="og:title" content="The Fight Is Too Easy :: XCOMIC.ME">
<a href="/chapter/chapter-2">Chapter 2</a>
<a href="/chapter/chapter-1">Chapter 1</a>`)
		case "/chapter/chapter-1":
			_, _ = fmt.Fprint(w, `<script>const pages = ["https://i01.img00.org/_f/page/1.webp"];</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector, ok := NewConnectors()["xcomicme"].(siteConnector)
	if !ok {
		t.Fatal("xcomic.me connector is not registered as a site connector")
	}
	connector.base = server.URL
	bookmark := model.Bookmark{Connector: "xcomicme", MangaID: server.URL + "/title/test-series", Title: "test-series"}
	chapters, err := connector.ListChapters(context.Background(), http.DefaultClient, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 2" || chapters[0].MangaTitle != "The Fight Is Too Easy" {
		t.Fatalf("chapters = %+v, want two title-route chapters with parsed manga title", chapters)
	}
	pages, err := connector.ListPages(context.Background(), http.DefaultClient, chapters[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != "https://i01.img00.org/_f/page/1.webp" {
		t.Fatalf("pages = %+v, want the embedded image from the chapter route", pages)
	}
}

func TestBookmarkFromXcomicMeSourceURL(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://xcomic.me/source/2vawxm")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "xcomicme" || bookmark.MangaID != "https://xcomic.me/source/2vawxm" {
		t.Fatalf("bookmark = %+v, want xcomicme source URL", bookmark)
	}
}
