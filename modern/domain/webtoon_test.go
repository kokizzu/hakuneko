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

func TestWebtoonListsEpisodesAndReaderImages(t *testing.T) {
	const mangaPath = "/en/thriller/pigpen/list"
	const chapterPath = "/en/thriller/pigpen/episode-1/viewer"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case mangaPath:
			_, _ = fmt.Fprint(w, `<html><body><div class="detail_header"><h2 class="genre g_thriller">Thriller</h2><h1 class="subj">PIGPEN</h1></div><ul id="_listUl"><li class="_episodeItem detail_list_item"><a class="detail_list_link" href="`+chapterPath+`?title_no=2275&amp;episode_no=2"><span class="subj">Episode 1</span></a></li></ul></body></html>`)
		case chapterPath:
			_, _ = fmt.Fprint(w, `<html><body><div class="viewer"><img class="_images" data-url="https://img.example/page1.jpg?type=q90"></div></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "webtoon", base: server.URL, kind: "webtoon", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "webtoon", MangaID: server.URL + mangaPath + "?title_no=2275", Title: "pigpen"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 {
		t.Fatalf("chapters = %+v; want one episode", chapters)
	}
	chapter := chapters[0]
	if chapter.Title != "Episode 1" || chapter.Language != "en" || chapter.ID != server.URL+chapterPath+"?title_no=2275&episode_no=2" {
		t.Fatalf("chapter = %+v", chapter)
	}
	if chapter.MangaTitle != "PIGPEN" || !strings.Contains(strings.Join(chapter.MangaTags, ","), "Thriller") {
		t.Fatalf("chapter metadata = %+v", chapter)
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapter)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != "https://img.example/page1.jpg?type=q90" || pages[0].Referer != chapter.ID {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestWebtoonListsEpisodesAcrossCatalogPages(t *testing.T) {
	const mangaPath = "/en/canvas/sample-series/list"
	const firstChapterPath = "/en/canvas/sample-series/episode-3/viewer"
	const secondChapterPath = "/en/canvas/sample-series/episode-2/viewer"
	var requestedPages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != mangaPath || r.URL.Query().Get("title_no") != "2275" {
			http.NotFound(w, r)
			return
		}
		page := r.URL.Query().Get("page")
		if page == "" {
			page = "1"
		}
		requestedPages = append(requestedPages, page)
		switch page {
		case "1":
			_, _ = fmt.Fprintf(w, `<html><body><div class="detail_header"><h1 class="subj">Sample Series</h1></div><ul id="_listUl"><li class="_episodeItem"><a class="detail_list_link" href="%s?title_no=2275&amp;episode_no=3"><span class="subj">Episode 3</span></a></li></ul><a href="%s?title_no=2275&amp;page=2">2</a><a href="%s?title_no=9999&amp;page=9">9</a></body></html>`, firstChapterPath, mangaPath, mangaPath)
		case "2":
			_, _ = fmt.Fprintf(w, `<html><body><ul id="_listUl"><li class="_episodeItem"><a class="detail_list_link" href="%s?title_no=2275&amp;episode_no=2"><span class="subj">Episode 2</span></a></li></ul></body></html>`, secondChapterPath)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "webtoon", base: server.URL, kind: "webtoon", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "webtoon", MangaID: server.URL + mangaPath + "?title_no=2275", Title: "Sample Series"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 {
		t.Fatalf("chapters = %+v; want both pages of the episode list", chapters)
	}
	if chapters[0].Title != "Episode 3" || chapters[1].Title != "Episode 2" {
		t.Fatalf("chapter titles = %q, %q; want Episode 3, Episode 2", chapters[0].Title, chapters[1].Title)
	}
	if len(requestedPages) != 2 || requestedPages[0] != "1" || requestedPages[1] != "2" {
		t.Fatalf("requested Webtoon pages = %v; want [1 2]", requestedPages)
	}
}
