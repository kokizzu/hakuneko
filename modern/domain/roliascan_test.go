package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRoliaScanListsEnglishChaptersAndPages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/example/":
			_, _ = fmt.Fprint(w, `<html><body data-manga-id="439407"></body></html>`)
		case "/auth/manga-chapters":
			if r.Method != http.MethodGet || r.URL.Query().Get("manga_id") != "439407" || r.URL.Query().Get("order") != "ASC" {
				t.Errorf("chapter-list request = %s %s, want ascending chapters for manga 439407", r.Method, r.URL.String())
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"success":true,"has_more":false,"chapters":[{"id":"439418","chapter":"1","language":"en","url":%q},{"id":"439428","chapter":"2","language":"en","url":%q}]}`, server.URL+"/read/example/ch1-439418/", server.URL+"/read/example/ch2-439428/")
		case "/auth/chapter-content":
			if r.URL.Query().Get("chapter_id") != "439418" {
				t.Errorf("chapter content ID = %q, want 439418", r.URL.Query().Get("chapter_id"))
			}
			if r.Header.Get("Referer") != server.URL+"/read/example/ch1-439418/" {
				t.Errorf("chapter content Referer = %q, want the chapter URL", r.Header.Get("Referer"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"success":true,"chapter_type":"media","images":["https://roliascan.org/storage/chapters/example/001.webp","https://roliascan.org/storage/chapters/example/002.webp"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "roliascan", base: server.URL, kind: "roliascan", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "roliascan", MangaID: server.URL + "/manga/example/", Title: "Example"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 1" || chapters[0].Language != "en" || chapters[0].ID != server.URL+"/read/example/ch1-439418/" || chapters[1].Title != "Chapter 2" {
		t.Fatalf("chapters = %+v, want two ascending English chapters", chapters)
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://roliascan.org/storage/chapters/example/001.webp" || pages[0].Referer != chapters[0].ID {
		t.Fatalf("pages = %+v, want two RoliaScan CDN images referred by chapter 1", pages)
	}
}

func TestRoliaScanCatalogSearchReturnsCanonicalMangaURL(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/search" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var request struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode search request: %v", err)
		}
		if request.Query != "Magokoro Scramble" || request.Limit != 20 {
			t.Errorf("search request = %+v, want query and limit 20", request)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"success":true,"results":[{"id":439407,"title":"Magokoro Scramble!","slug":"magokoro-scramble","permalink":%q}]}`, server.URL+"/manga/magokoro-scramble")
	}))
	defer server.Close()

	connector := siteConnector{id: "roliascan", base: server.URL, kind: "roliascan", defaultLanguage: "en"}
	results, err := connector.SearchManga(context.Background(), server.Client(), "Magokoro Scramble")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Title != "Magokoro Scramble!" || results[0].ID != "439407" || results[0].URL != server.URL+"/manga/magokoro-scramble/" {
		t.Fatalf("catalog results = %+v, want a canonical RoliaScan title page", results)
	}
}

func TestRoliaScanCatalogRejectsUnexpectedResultHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"success":true,"results":[{"id":1,"title":"Example","slug":"example","permalink":"https://untrusted.invalid/manga/example"}]}`)
	}))
	defer server.Close()

	connector := siteConnector{id: "roliascan", base: server.URL, kind: "roliascan", defaultLanguage: "en"}
	_, err := connector.SearchManga(context.Background(), server.Client(), "Example")
	if err == nil || !strings.Contains(err.Error(), "unexpected host") {
		t.Fatalf("catalog search error = %v, want unexpected host rejection", err)
	}
}

func TestRoliaScanChapterURLImportsAsMangaBookmark(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://roliascan.com/read/magokoro-scramble/ch17-439504/")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "roliascan" || bookmark.MangaID != "https://roliascan.com/manga/magokoro-scramble/" {
		t.Fatalf("bookmark = %+v, want canonical RoliaScan manga URL", bookmark)
	}
}
