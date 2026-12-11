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

func TestMangaDotListsPointGifterEnglishChaptersAndPages(t *testing.T) {
	const mangaPath = "/manga/22331"
	const chapterPath = "/chapter/3208575"
	const chapterURLSuffix = "?source=user"
	const pagePath = "/chapters/manga_22331/chapter_28_3_g16345/001.webp"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case mangaPath:
			if r.Header.Get("Referer") != server.URL {
				t.Errorf("manga page Referer = %q, want %q", r.Header.Get("Referer"), server.URL)
			}
			_, _ = fmt.Fprint(w, `<html><head><meta property="og:title" content="The Strongest Solo Life in Another World of a Point Gifter. | MangaDot"></head><body>
				<h1><span data-tl-en="">The Strongest Solo Life in Another World of a Point Gifter.</span><span data-tl-show="ro">Point Gifter no Isekai Saikyou Slow Life</span></h1>
				<div class="flex flex-wrap items-center gap-1.5"><a href="/search?genre=Action&amp;page=1">Action</a><a href="/search?genre=Fantasy&amp;page=1">Fantasy</a></div>
				<a href="/chapter/3208575?source=user" aria-label="Ch. 28.3: Chapter 28.3 (English, Thunderscans), unread"></a>
				<a href="/chapter/3208574?source=user" aria-label="Ch. 28.2: Chapter 28.2 (Japanese, Raw), unread"></a>
				<a href="/chapter/3208573?source=user" aria-label="Ch. 28.1: Chapter 28.1, 2 versions, unread"></a>
			</body></html>`)
		case chapterPath:
			if r.URL.Query().Get("source") != "user" {
				t.Errorf("chapter query = %q, want source=user", r.URL.RawQuery)
			}
			if r.Header.Get("Referer") != server.URL {
				t.Errorf("chapter page Referer = %q, want site origin", r.Header.Get("Referer"))
			}
			_, _ = fmt.Fprintf(w, `<html><head><link rel="preload" as="image" href=%q></head><body><img class="reader-fp-img" src=%q></body></html>`, pagePath, pagePath)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "mangadot", base: server.URL, kind: "mangadot", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangadot", MangaID: server.URL + mangaPath, Title: "22331"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "Chapter 28.3" || chapters[0].Language != "en" || chapters[0].ID != server.URL+chapterPath+chapterURLSuffix {
		t.Fatalf("chapters = %+v, want only the English Chapter 28.3 source", chapters)
	}
	if chapters[0].MangaTitle != "The Strongest Solo Life in Another World of a Point Gifter." || !reflect.DeepEqual(chapters[0].MangaTags, []string{"Action", "Fantasy"}) {
		t.Fatalf("manga metadata = title %q tags %v", chapters[0].MangaTitle, chapters[0].MangaTags)
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != server.URL+pagePath || pages[0].Referer != server.URL+chapterPath+chapterURLSuffix {
		t.Fatalf("pages = %+v, want the reader image with its chapter URL as Referer", pages)
	}
}

func TestMangaDotBookmarkURLIsRecognized(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://mangadot.net/manga/22331")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "mangadot" || bookmark.MangaID != "https://mangadot.net/manga/22331" {
		t.Fatalf("bookmark = %+v, want MangaDot manga 22331", bookmark)
	}
}
