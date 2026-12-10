package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestBookmarkFromURLRecognizesLonerLifeComicEasel(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://lonerlifeinanotherworld.website/manga/hitoribocchi-no-isekai-kouryaku-chapter-238-2/")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "lonerlife" || bookmark.Title != "Loner Life in Another World" {
		t.Fatalf("bookmark = %+v; want Loner Life Comic Easel source", bookmark)
	}
}

func TestComicEaselListsNumericChaptersAcrossWordPressPages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wp-json/wp/v2/comic" {
			http.NotFound(w, r)
			return
		}
		if got := r.URL.Query().Get("search"); got != "hitoribocchi-no-isekai-kouryaku" {
			t.Errorf("search = %q; want series slug", got)
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Errorf("per_page = %q; want 100", got)
		}
		w.Header().Set("X-WP-TotalPages", "2")
		var posts []map[string]any
		switch r.URL.Query().Get("page") {
		case "1":
			posts = []map[string]any{
				{"slug": "hitoribocchi-no-isekai-kouryaku-chapter-341", "link": server.URL + "/chapter-341/", "title": map[string]string{"rendered": "Hitoribocchi no Isekai Kouryaku Chapter 341"}},
				{"slug": "hitoribocchi-no-isekai-kouryaku-chapter-128-1", "link": server.URL + "/chapter-128-1/", "title": map[string]string{"rendered": "Hitoribocchi no Isekai Kouryaku Chapter 128.1"}},
				{"slug": "hitoribocchi-no-isekai-kouryaku-chapter-12", "link": server.URL + "/chapter-12/", "title": map[string]string{"rendered": "Hitoribocchi no Isekai Kouryaku Chapter 12"}},
			}
		case "2":
			posts = []map[string]any{
				{"slug": "hitoribocchi-no-isekai-kouryaku-chapter-238-2", "link": server.URL + "/chapter-238-2/", "title": map[string]string{"rendered": "Hitoribocchi no Isekai Kouryaku Chapter 238.2"}},
				{"slug": "different-manga-chapter-9", "link": server.URL + "/other/", "title": map[string]string{"rendered": "Other Manga Chapter 9"}},
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(posts)
	}))
	defer server.Close()

	connector := siteConnector{id: "lonerlife", base: server.URL, kind: "comic-easel", defaultLanguage: "en"}
	bookmark := model.Bookmark{
		Connector: "lonerlife",
		MangaID:   server.URL + "/manga/hitoribocchi-no-isekai-kouryaku-chapter-238-2/",
		Title:     "Loner Life in Another World",
	}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(chapters))
	for i, chapter := range chapters {
		got[i] = chapter.Title
		if chapter.Language != "en" {
			t.Errorf("chapter %q language = %q; want en", chapter.Title, chapter.Language)
		}
	}
	want := []string{"Chapter 12", "Chapter 128.1", "Chapter 238.2", "Chapter 341"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chapter titles = %v; want %v", got, want)
	}
}

func TestComicEaselReadsOnlyEntryContentImages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/chapter-238-2/" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`<html><body><img src="/header.jpg"><div class="entry-content"><p><img loading="eager" src="/pages/01.jpg"><img loading="lazy" data-src="https://cdn.example.test/Loner Life/02.jpg"></p></div></body></html>`))
	}))
	defer server.Close()

	connector := siteConnector{id: "lonerlife", base: server.URL, kind: "comic-easel", defaultLanguage: "en"}
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: server.URL + "/manga/chapter-238-2/"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != server.URL+"/pages/01.jpg" || pages[1].URL != "https://cdn.example.test/Loner%20Life/02.jpg" {
		t.Fatalf("pages = %+v; want the two images inside the chapter content", pages)
	}
}
