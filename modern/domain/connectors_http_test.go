package domain

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestFetchJSONExplainsHTMLVerificationResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>Browser verification</title></head><body>Verification failed</body></html>`)
	}))
	defer server.Close()

	var response struct {
		Data []string `json:"data"`
	}
	err := fetchJSON(context.Background(), server.Client(), server.URL, "", &response)
	if err == nil {
		t.Fatal("fetchJSON accepted an HTML verification page")
	}
	for _, expected := range []string{"HTML page instead of JSON", "edge challenge"} {
		if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(expected)) {
			t.Errorf("fetchJSON error %q does not contain %q", err, expected)
		}
	}
}

func TestFetchJSONPreservesMalformedJSONError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `not-json`)
	}))
	defer server.Close()

	var response struct {
		Data []string `json:"data"`
	}
	err := fetchJSON(context.Background(), server.Client(), server.URL, "", &response)
	if err == nil || !strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("fetchJSON error = %v, want malformed JSON decoding error", err)
	}
}

func TestKissMangaInLoadsWordPressChaptersWithSessionCookie(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/manga/example/":
			http.SetCookie(w, &http.Cookie{Name: "manga_session", Value: "ready", Path: "/"})
			_, _ = io.WriteString(w, `<html><head><title>Example</title></head><body><div id="manga-chapters-holder" data-id="943"></div></body></html>`)
		case r.Method == http.MethodPost && r.URL.Path == "/manga/example/ajax/chapters/":
			if r.URL.Query().Get("t") != "1" {
				t.Errorf("chapter endpoint query = %q, want t=1", r.URL.RawQuery)
				http.Error(w, "missing chapter page selector", http.StatusBadRequest)
				return
			}
			if cookie, err := r.Cookie("manga_session"); err != nil || cookie.Value != "ready" {
				t.Errorf("chapter request session cookie = %v, want manga_session=ready", err)
				http.Error(w, "session cookie missing", http.StatusForbidden)
				return
			}
			if r.Header.Get("Referer") != "http://"+r.Host+"/manga/example/" {
				t.Errorf("chapter request referer = %q, want manga page", r.Header.Get("Referer"))
				http.Error(w, "referer missing", http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `<ul><li><a class="wp-manga-chapter" href="/manga/example/chapter-1">Chapter 1</a></li></ul>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := server.Client()
	client.Jar = jar
	connector := siteConnector{id: "kissmangain", base: server.URL, kind: "wordpress", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "kissmangain", MangaID: server.URL + "/manga/example/", Title: "Example"}
	chapters, err := connector.ListChapters(context.Background(), client, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "Chapter 1" || chapters[0].Language != "en" || chapters[0].ID != server.URL+"/manga/example/chapter-1" {
		t.Fatalf("chapters = %+v, want the site's single English chapter", chapters)
	}
}

func TestMangaTownLoadsInlineChapterImages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/example/c001/" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `<html><body><div class="manga_read"><img class="image" src="/store/page-1.jpg" alt="Example Chapter 1 Page 1"><img class="image" src="/store/page-2.jpg" alt="Example Chapter 1 Page 2"></div></body></html>`)
	}))
	defer server.Close()

	chapterURL := server.URL + "/manga/example/c001/"
	pages, err := mangaTownPages(context.Background(), server.Client(), server.URL, chapterURL)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("pages = %+v, want both inline page images", pages)
	}
	wantURLs := []string{server.URL + "/store/page-1.jpg", server.URL + "/store/page-2.jpg"}
	for i, page := range pages {
		wantURL := wantURLs[i]
		if page.URL != wantURL {
			t.Errorf("page %d URL = %q, want %q", i+1, page.URL, wantURL)
		}
		if page.Referer != server.URL {
			t.Errorf("page %d referer = %q, want %q", i+1, page.Referer, server.URL)
		}
	}
}
