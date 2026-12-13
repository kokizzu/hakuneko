package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestArcticColdWarConnectorRegistrationAndBookmarkNormalization(t *testing.T) {
	connector, ok := NewConnectors()["arcticcoldwar"].(arcticColdWarConnector)
	if !ok {
		t.Fatal("arcticcoldwar connector is not registered")
	}
	if connector.base != "https://arcticcoldwar.com" {
		t.Fatalf("connector base = %q, want https://arcticcoldwar.com", connector.base)
	}

	bookmark, err := BookmarkFromURL("https://arcticcoldwar.com/manga/arctic-cold-war-chapter-63/")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "arcticcoldwar" || bookmark.Title != "Arctic Cold War" || bookmark.MangaID != "https://arcticcoldwar.com/" {
		t.Fatalf("bookmark = %+v, want canonical Arctic Cold War series bookmark", bookmark)
	}

	var found bool
	for _, source := range AvailableSources() {
		if source.ID != "arcticcoldwar" {
			continue
		}
		found = true
		if source.URL != "https://arcticcoldwar.com" || source.Language != "en" || !source.Searchable {
			t.Fatalf("source descriptor = %+v, want searchable English source", source)
		}
	}
	if !found {
		t.Fatal("arcticcoldwar is missing from available sources")
	}
}

func TestArcticColdWarCatalogSearchReturnsSeriesResult(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wp-json/wp/v2/search" || r.URL.Query().Get("search") != "Arctic Cold War" {
			t.Errorf("request = %s %s, want Arctic Cold War WordPress search", r.Method, r.URL.String())
		}
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q, want 100", r.URL.Query().Get("per_page"))
		}
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"title": "Arctic Cold War Chapter 63", "url": server.URL + "/manga/arctic-cold-war-chapter-63/"},
			{"title": "Terms of Service", "url": server.URL + "/terms-of-service/"},
		})
	}))
	defer server.Close()

	results, err := (arcticColdWarConnector{base: server.URL}).SearchManga(context.Background(), server.Client(), "Arctic Cold War")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Title != "Arctic Cold War" || results[0].URL != server.URL+"/manga/arctic-cold-war-chapter-63/" {
		t.Fatalf("search results = %+v, want one normalized series result", results)
	}
}

func TestArcticColdWarListsEnglishChaptersInNumericOrder(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wp-json/wp/v2/search" || r.URL.Query().Get("search") != "Arctic Cold War" {
			t.Errorf("request = %s %s, want Arctic Cold War WordPress search", r.Method, r.URL.String())
		}
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"title": "Arctic Cold War Chapter 63", "url": server.URL + "/manga/arctic-cold-war-chapter-63/"},
			{"title": "Arctic Cold War chapter 1", "url": server.URL + "/manga/arctic-cold-war-chapter-1/"},
			{"title": "Terms of Service", "url": server.URL + "/terms-of-service/"},
		})
	}))
	defer server.Close()

	chapters, err := (arcticColdWarConnector{base: server.URL}).ListChapters(context.Background(), server.Client(), model.Bookmark{
		Connector: "arcticcoldwar",
		MangaID:   server.URL + "/",
		Title:     "Arctic Cold War",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 {
		t.Fatalf("got %d chapters, want 2: %+v", len(chapters), chapters)
	}
	if chapters[0].Title != "Chapter 1" || chapters[1].Title != "Chapter 63" {
		t.Fatalf("chapter titles = %q, %q; want numeric ascending order", chapters[0].Title, chapters[1].Title)
	}
	for _, chapter := range chapters {
		if chapter.Language != "en" {
			t.Errorf("chapter %q language = %q, want en", chapter.Title, chapter.Language)
		}
	}
}

func TestArcticColdWarListsOnlyChapterImages(t *testing.T) {
	var server *httptest.Server
	var chapterURL string
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/arctic-cold-war-chapter-63/" {
			t.Errorf("chapter path = %q", r.URL.Path)
		}
		chapterURL = server.URL + r.URL.Path
		_, _ = fmt.Fprint(w, `<html><body>
<div class="separator" style="clear: both;text-align: center">
  <img src="https://cdn.black-clover.org/file/mookitosh/frozen-frontiers/chapter-63/1.webp" alt="Frozen Frontiers chapter 63" />
  <img data-src="https://cdn.black-clover.org/file/mookitosh/frozen-frontiers/chapter-63/24.webp" alt="Frozen Frontiers chapter 63" />
  <img src="https://cdn.black-clover.org/file/mookitosh/frozen-frontiers/chapter-63/ad.webp" alt="advertisement" />
</div>
<div class="wp-block-image"><figure><img src="https://cdn.black-clover.org/file/leveling/arctic-cold-war/chapter-63/25.webp" alt="Frozen Frontiers chapter 63" /></figure></div>
<img src="https://cdn.black-clover.org/file/mookitosh/frozen-frontiers/chapter-63/25.webp" alt="outside reader" />
</body></html>`)
	}))
	defer server.Close()

	pages, err := (arcticColdWarConnector{base: server.URL}).ListPages(context.Background(), server.Client(), Chapter{
		ID: server.URL + "/manga/arctic-cold-war-chapter-63/",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 3 {
		t.Fatalf("got %d pages, want only the numbered webp pages in supported reader containers: %+v", len(pages), pages)
	}
	want := []string{
		"https://cdn.black-clover.org/file/mookitosh/frozen-frontiers/chapter-63/1.webp",
		"https://cdn.black-clover.org/file/mookitosh/frozen-frontiers/chapter-63/24.webp",
		"https://cdn.black-clover.org/file/leveling/arctic-cold-war/chapter-63/25.webp",
	}
	for i := range want {
		if pages[i].URL != want[i] {
			t.Errorf("page %d URL = %q, want %q", i+1, pages[i].URL, want[i])
		}
		if pages[i].Referer != chapterURL {
			t.Errorf("page %d Referer = %q, want %q", i+1, pages[i].Referer, chapterURL)
		}
	}
}

func TestArcticColdWarRejectsInvalidSearchQuery(t *testing.T) {
	_, err := (arcticColdWarConnector{base: "https://arcticcoldwar.com"}).SearchManga(context.Background(), http.DefaultClient, "  ")
	if err == nil {
		t.Fatal("empty search query should fail")
	}
}
