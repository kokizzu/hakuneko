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

func TestNHentaiConnectorLoadsGalleryAndBuildsPageURLs(t *testing.T) {
	var userAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgent = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/api/v2/galleries/529925":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"id":529925,"media_id":"media-123","title":{"english":"Example translated title","pretty":"Example title"},"num_pages":2,"pages":[{"number":1,"path":"/galleries/media-123/1.webp","width":900,"height":1200},{"number":2,"path":"/galleries/media-123/2.jpg","width":900,"height":1200}],"tags":[{"type":"language","name":"English","slug":"english"}]}`)
		case "/api/v2/cdn":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"image_servers":["https://i1.nhentai.net"],"thumb_servers":["https://t1.nhentai.net"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := &nhentaiConnector{base: server.URL}
	bookmark := model.Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/529925/", Title: "nHentai gallery 529925"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "529925" || chapters[0].Title != "Example translated title" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://i1.nhentai.net/galleries/media-123/1.webp" || pages[1].URL != "https://i1.nhentai.net/galleries/media-123/2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
	if pages[0].Referer != strings.TrimRight(server.URL, "/")+"/g/529925/" {
		t.Fatalf("page referer = %q", pages[0].Referer)
	}
	if !strings.HasPrefix(userAgent, "HakuNeko-Modern/") {
		t.Fatalf("nHentai API User-Agent = %q", userAgent)
	}
}

func TestNHentaiConnectorSupportsLegacyPageTypesAndKeepsOtherLanguagesOutOfAutomaticQueue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/galleries/777" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":777,"media_id":"old-media","title":{"japanese":"タイトル"},"num_pages":2,"images":{"pages":[{"t":"j"},{"t":"p"}]},"tags":[{"type":"language","name":"Japanese","slug":"japanese"}]}`)
	}))
	defer server.Close()

	connector := &nhentaiConnector{base: server.URL}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{MangaID: "https://nhentai.net/g/777/"})
	if err != nil {
		t.Fatal(err)
	}
	if chapters[0].Title != "タイトル" || chapters[0].Language != "other" {
		t.Fatalf("chapter metadata = %+v", chapters[0])
	}
	gallery := connector.galleries["777"]
	if len(gallery.Pages) != 2 || gallery.Pages[0].Path != "/galleries/old-media/1.jpg" || gallery.Pages[1].Path != "/galleries/old-media/2.png" {
		t.Fatalf("legacy pages = %+v", gallery.Pages)
	}
}

func TestNHentaiGalleryIDRejectsNonGalleryURLs(t *testing.T) {
	for _, input := range []string{"https://nhentai.net/", "https://nhentai.net/g/not-a-number/", "https://nhentai.net/g/123/other", "../123"} {
		if id, err := nhentaiGalleryID(input); err == nil {
			t.Errorf("nhentaiGalleryID(%q) = %q, want error", input, id)
		}
	}
}
