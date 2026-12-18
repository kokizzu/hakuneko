package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestYSKComicsURLIsRegisteredEnglishSource(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://www.ysk-comics.com/en/comic/Animosity-2016")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "yskcomics" || bookmark.MangaID != "https://www.ysk-comics.com/en/comic/Animosity-2016" {
		t.Fatalf("bookmark = %+v; want YSK Comics canonical series URL", bookmark)
	}

	for _, source := range AvailableSources() {
		if source.ID != "yskcomics" {
			continue
		}
		if source.URL != "https://www.ysk-comics.com" || source.Language != "en" {
			t.Fatalf("YSK Comics source metadata = %+v; want English source at canonical host", source)
		}
		return
	}
	t.Fatal("YSK Comics is missing from the available source list")
}

func TestYSKComicsRejectsChapterAndForeignURLsAsBookmarks(t *testing.T) {
	for _, raw := range []string{
		"https://www.ysk-comics.com/en/chapter/animosity-2016-27",
		"https://example.com/en/comic/Animosity-2016",
	} {
		if _, err := BookmarkFromURL(raw); err == nil || !strings.Contains(err.Error(), "no Go connector") {
			t.Errorf("BookmarkFromURL(%q) error = %v; want an unregistered URL error", raw, err)
		}
	}
}

func TestYSKComicsListsPaginatedEnglishIssuesWithTagsAndImages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Referer"); got != server.URL+"/" && got != server.URL+"/en/chapter/test-series-2" {
			t.Errorf("Referer = %q; want series or chapter page", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/comics/Test-Series":
			_, _ = fmt.Fprint(w, `{"status":true,"message":"show one comics","data":{"full_name":"Test Series (2019)","language_code":"en","genres":[{"name":"Action"},{"name":"Science Fiction"}]}}`)
		case "/api/v1/comics/Test-Series/chapters":
			switch r.URL.Query().Get("page") {
			case "1":
				_, _ = fmt.Fprint(w, `{"status":true,"message":"show pagination chapters","data":{"data_messages":[{"name":"Test Series (2019) 2#","slug":"test-series-2"},{"name":"Test Series (2019) 10#","slug":"test-series-10"}],"meta":{"total":3,"per_page":2,"current_page":1,"total_pages":2}}}`)
			case "2":
				_, _ = fmt.Fprint(w, `{"status":true,"message":"show pagination chapters","data":{"data_messages":[{"name":"Test Series (2019) 11#","slug":"test-series-11"}],"meta":{"total":3,"per_page":2,"current_page":2,"total_pages":2}}}`)
			default:
				t.Errorf("unexpected chapter page %q", r.URL.Query().Get("page"))
				http.NotFound(w, r)
			}
		case "/api/v1/chapters/test-series-2/images":
			_, _ = fmt.Fprintf(w, `{"status":true,"message":"get images","data":[%q,%q,%q]}`, server.URL+"/images/1.jpg", server.URL+"/images/2.jpg", server.URL+"/images/2.jpg")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	connector := yskComicsConnector{siteBase: server.URL, apiBase: server.URL + "/api/v1", cdnHost: serverURL.Hostname()}
	bookmark := model.Bookmark{Connector: "yskcomics", MangaID: server.URL + "/en/comic/Test-Series", Title: "Test Series"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 {
		t.Fatalf("got %d chapters, want all three pages of the chapter list: %+v", len(chapters), chapters)
	}
	wantTitles := []string{"Test Series Issue #2", "Test Series Issue #10", "Test Series Issue #11"}
	for index, want := range wantTitles {
		chapter := chapters[index]
		if chapter.Title != want || chapter.Language != "en" || chapter.MangaTitle != "Test Series (2019)" {
			t.Fatalf("chapter %d = %+v; want title %q, English, and series metadata", index, chapter, want)
		}
		if strings.Join(chapter.MangaTags, ",") != "Action,Science Fiction" {
			t.Fatalf("chapter %d tags = %v", index, chapter.MangaTags)
		}
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != server.URL+"/images/1.jpg" || pages[1].URL != server.URL+"/images/2.jpg" {
		t.Fatalf("pages = %+v; want unique pages in source order", pages)
	}
	for _, page := range pages {
		if page.Referer != chapters[0].ID {
			t.Errorf("page referer = %q; want chapter URL %q", page.Referer, chapters[0].ID)
		}
	}
}

func TestYSKComicsRejectsNonEnglishAndUntrustedImageURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/comics/Test-Series":
			_, _ = fmt.Fprint(w, `{"status":true,"data":{"full_name":"Test Series","language_code":"ar"}}`)
		case "/api/v1/chapters/test-series-1/images":
			_, _ = fmt.Fprint(w, `{"status":true,"data":["https://example.com/page.jpg"]}`)
		default:
			_, _ = fmt.Fprint(w, `{"status":true,"data":{"data_messages":[{"name":"Test Series 1#","slug":"test-series-1"}],"meta":{"total":1,"per_page":12,"current_page":1,"total_pages":1}}}`)
		}
	}))
	defer server.Close()
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	connector := yskComicsConnector{siteBase: server.URL, apiBase: server.URL + "/api/v1", cdnHost: serverURL.Hostname()}
	bookmark := model.Bookmark{Connector: "yskcomics", MangaID: server.URL + "/en/comic/Test-Series", Title: "Test Series"}
	if _, err := connector.ListChapters(context.Background(), server.Client(), bookmark); err == nil || !strings.Contains(err.Error(), "only English") {
		t.Fatalf("non-English title error = %v; want language rejection", err)
	}

	chapter := Chapter{ID: server.URL + "/en/chapter/test-series-1", Title: "Test Series Issue #1", Language: "en"}
	if _, err := connector.ListPages(context.Background(), server.Client(), chapter); err == nil || !strings.Contains(err.Error(), "invalid image URL") {
		t.Fatalf("foreign image URL error = %v; want rejection", err)
	}
}

func TestYSKComicsAnimosityIssueTitleMatchesExistingDownloadedSource(t *testing.T) {
	got := yskChapterTitle("Animosity (2016) 27#")
	if got != "Animosity Issue #27" {
		t.Fatalf("YSK issue title = %q; want exact cross-source issue title", got)
	}
	if !SameCanonicalChapterTitle(got, "Animosity Issue #27") {
		t.Fatalf("normalized YSK title %q does not match the existing XoxoComic title", got)
	}
}
