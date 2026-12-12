package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaUnoConnectorListsSupportedChaptersAndPages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept"), "application/json") {
			t.Errorf("Accept = %q; want JSON", r.Header.Get("Accept"))
		}
		switch r.URL.Path {
		case "/api/manga/loner-life-in-another-world":
			if got := r.Header.Get("Referer"); got != server.URL+"/m/loner-life-in-another-world" {
				t.Errorf("manga API Referer = %q", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"manga": map[string]any{"english_title": "Loner Life in Another World"},
				"chapters": []map[string]any{
					{"id": 16955513, "title": "Chapter 26.1", "chapter_number": "26.1000", "language": "en", "page_count": 27},
					{"id": 16955512, "title": "Chapter 26.2", "chapter_number": "26.2000", "language": "en", "page_count": 27},
					{"id": 16955511, "title": "Chapter 27", "chapter_number": "27", "language": "id", "page_count": 8},
				},
			})
		case "/api/chapter/16955513":
			if got := r.Header.Get("Referer"); got != server.URL+"/r/loner-life-in-another-world/16955513" {
				t.Errorf("chapter API Referer = %q", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pages": []string{"https://cdn.example/page-1.webp", "https://cdn.example/page-2.webp"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := mangaUnoConnector{base: server.URL}
	bookmark := model.Bookmark{
		Connector: "mangauno",
		MangaID:   server.URL + "/m/loner-life-in-another-world",
		Title:     "Loner Life in Another World",
	}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 {
		t.Fatalf("chapters = %+v; want English and Indonesian chapters", chapters)
	}
	if chapters[0].ID != "mangauno:loner-life-in-another-world:16955513" || chapters[0].Title != "Chapter 26.1" || chapters[0].Language != "en" {
		t.Fatalf("first chapter = %+v", chapters[0])
	}
	if chapters[0].MangaTitle != "Loner Life in Another World" {
		t.Fatalf("manga title = %q", chapters[0].MangaTitle)
	}
	if chapters[2].Language != "id" {
		t.Fatalf("Indonesian chapter language = %q", chapters[2].Language)
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://cdn.example/page-1.webp" || pages[1].URL != "https://cdn.example/page-2.webp" {
		t.Fatalf("pages = %+v; want both CDN pages", pages)
	}
	if pages[0].Referer != server.URL+"/r/loner-life-in-another-world/16955513" {
		t.Fatalf("page Referer = %q", pages[0].Referer)
	}
}

func TestMangaUnoCatalogSearchUsesItsJSONAPI(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/search/advanced" || r.URL.Query().Get("title") != "Loner Life in Another World" || r.URL.Query().Get("limit") != "24" {
			t.Errorf("search URL = %s", r.URL.String())
		}
		if r.Header.Get("Origin") != server.URL || r.Header.Get("Referer") != server.URL+"/search?title=Loner+Life+in+Another+World" {
			t.Errorf("Origin/Referer = %q / %q", r.Header.Get("Origin"), r.Header.Get("Referer"))
		}
		if !strings.Contains(r.Header.Get("Accept"), "application/json") || !strings.Contains(r.Header.Get("User-Agent"), "Chrome/126.0") {
			t.Errorf("search headers missing JSON/browser identity: Accept=%q User-Agent=%q", r.Header.Get("Accept"), r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": 28943, "slug": "loner-life-in-another-world", "title": "Hitoribocchi no Isekai Kouryaku", "english_title": "Loner Life in Another World"},
				{"id": 42, "slug": "series-without-title", "title": "", "english_title": ""},
			},
			"total":      2,
			"totalPages": 1,
		})
	}))
	defer server.Close()

	connector := mangaUnoConnector{base: server.URL}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Loner Life in Another World ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{{
		ID:    "loner-life-in-another-world",
		Title: "Loner Life in Another World",
		URL:   server.URL + "/m/loner-life-in-another-world",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MangaUno catalog search = %+v, want %+v", got, want)
	}
}

func TestMangaUnoBookmarkURL(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://manga.uno/m/loner-life-in-another-world")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "mangauno" || bookmark.Title != "loner life in another world" || bookmark.MangaID != "https://manga.uno/m/loner-life-in-another-world" {
		t.Fatalf("bookmark = %+v", bookmark)
	}
}

type mangaUnoAugmentFixture struct {
	id       string
	chapters []Chapter
	pages    []Page
}

func (c mangaUnoAugmentFixture) ID() string { return c.id }

func (c mangaUnoAugmentFixture) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	return c.chapters, nil
}

func (c mangaUnoAugmentFixture) ListPages(context.Context, *http.Client, Chapter) ([]Page, error) {
	return c.pages, nil
}

func TestChapterAugmentationAddsOnlyConfiguredMangaUnoChapters(t *testing.T) {
	bookmark := model.Bookmark{
		Connector: "mangahere",
		MangaID:   "/manga/hitoribocchi_no_isekai_kouryaku/",
		Title:     "Hitoribocchi no Isekai Kouryaku",
	}
	provider := mangaUnoAugmentFixture{
		id: "mangauno",
		chapters: []Chapter{
			{ID: "mangauno:loner-life-in-another-world:16955513", Title: "Chapter 26.1", Language: "en"},
			{ID: "mangauno:loner-life-in-another-world:16955512", Title: "Chapter 26.2", Language: "en"},
			{ID: "mangauno:loner-life-in-another-world:16955511", Title: "Chapter 27", Language: "en"},
		},
		pages: []Page{{URL: "https://cdn.example/page.webp", Referer: "https://manga.uno/r/loner-life-in-another-world/16955513"}},
	}
	routes := map[string]chapterAugmentRoute{
		bookmark.MangaID: {
			connectorID: "mangauno",
			mangaID:     "https://manga.uno/m/loner-life-in-another-world",
			chapterNumbers: map[string]struct{}{
				"26.1": {},
				"26.2": {},
			},
		},
	}

	chapters, err := augmentChapterList(context.Background(), http.DefaultClient, bookmark, []Chapter{
		{ID: "mangahere-ch1", Title: "Ch.1", Language: "en"},
	}, map[string]Connector{"mangauno": provider}, routes)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 || chapters[1].Title != "Ch.26.1" || chapters[2].Title != "Ch.26.2" {
		t.Fatalf("augmented chapters = %+v; want original plus only 26.1 and 26.2", chapters)
	}
	if !strings.HasPrefix(chapters[1].ID, "fallback:mangauno:") || !strings.HasPrefix(chapters[2].ID, "fallback:mangauno:") {
		t.Fatalf("augmented chapter IDs = %q, %q; want MangaUno page routes", chapters[1].ID, chapters[2].ID)
	}

	connector := siteConnector{id: "mangahere", chapterAugmentConnectors: map[string]Connector{"mangauno": provider}}
	pages, err := connector.ListPages(context.Background(), http.DefaultClient, chapters[1])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != "https://cdn.example/page.webp" {
		t.Fatalf("routed pages = %+v; want MangaUno CDN page", pages)
	}

	withExisting26 := []Chapter{
		{ID: "mangahere-ch1", Title: "Ch.1", Language: "en"},
		{ID: "mangahere-261", Title: "Ch.26.1", Language: "en"},
	}
	chapters, err = augmentChapterList(context.Background(), http.DefaultClient, bookmark, withExisting26, map[string]Connector{"mangauno": provider}, routes)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 || chapters[2].Title != "Ch.26.2" {
		t.Fatalf("existing-chapter merge = %+v; want no duplicate 26.1 and one new 26.2", chapters)
	}
}

func TestMangaHereListChaptersUsesConfiguredMangaUnoAugmentation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/hitoribocchi_no_isekai_kouryaku/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><title>Hitoribocchi no Isekai Kouryaku</title></head><body><div id="chapterlist"><a href="/manga/hitoribocchi_no_isekai_kouryaku/c001/1.html"><p class="title3">Ch.1</p></a></div></body></html>`))
		case "/api/manga/loner-life-in-another-world":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"manga": map[string]any{"english_title": "Loner Life in Another World"},
				"chapters": []map[string]any{
					{"id": 16955513, "title": "Chapter 26.1", "chapter_number": "26.1000", "language": "en"},
					{"id": 16955512, "title": "Chapter 26.2", "chapter_number": "26.2000", "language": "en"},
					{"id": 16955511, "title": "Chapter 27", "chapter_number": "27", "language": "en"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	bookmark := model.Bookmark{
		Connector: "mangahere",
		MangaID:   "/manga/hitoribocchi_no_isekai_kouryaku/",
		Title:     "Hitoribocchi no Isekai Kouryaku",
	}
	connector := siteConnector{
		id: "mangahere", base: server.URL, kind: "mangahere", defaultLanguage: "en",
		chapterAugmentConnectors: map[string]Connector{"mangauno": mangaUnoConnector{base: server.URL}},
		chapterAugmentRoutes: map[string]chapterAugmentRoute{
			bookmark.MangaID: {
				connectorID: "mangauno",
				mangaID:     server.URL + "/m/loner-life-in-another-world",
				chapterNumbers: map[string]struct{}{
					"26.1": {},
					"26.2": {},
				},
			},
		},
	}

	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 3 || chapters[0].Title != "Ch.1" || chapters[1].Title != "Ch.26.1" || chapters[2].Title != "Ch.26.2" {
		t.Fatalf("MangaHere ListChapters() = %+v; want original chapter plus configured 26.1 and 26.2 only", chapters)
	}
}

func TestMangaUnoChapterNumberNormalizesFixedPrecision(t *testing.T) {
	for input, want := range map[string]string{"26.1000": "26.1", "26.2000": "26.2", "330.0000": "330", "026.0100": "26.01"} {
		if got := mangaUnoChapterNumber(input); got != want {
			t.Errorf("mangaUnoChapterNumber(%q) = %q; want %q", input, got, want)
		}
	}
}
