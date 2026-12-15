package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaDexCatalogSearchReturnsStableTitleResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("title"); got != "Alpha" {
			t.Errorf("title query = %q, want Alpha", got)
		}
		if r.URL.Query().Get("limit") != "100" || r.URL.Query().Get("order[relevance]") != "desc" {
			t.Errorf("search query parameters = %s", r.URL.RawQuery)
		}
		if r.Header.Get("User-Agent") != mangaDexUserAgent {
			t.Errorf("User-Agent = %q, want %q", r.Header.Get("User-Agent"), mangaDexUserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":[
			{"id":"manga-1","attributes":{"title":{"en":"Alpha"},"altTitles":[]}},
			{"id":"manga-2","attributes":{"title":{"ja":"アルファ"},"altTitles":[{"en":"Alpha Story"}]}},
			{"id":"manga-2","attributes":{"title":{"en":"Duplicate"},"altTitles":[]}},
			{"id":"manga-3","attributes":{"title":{},"altTitles":[]}}
		]}`)
	}))
	defer server.Close()

	connector := mangaDexConnector{apiBase: server.URL}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Alpha ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{
		{ID: "manga-1", Title: "Alpha", URL: "https://mangadex.org/title/manga-1"},
		{ID: "manga-2", Title: "Alpha Story", URL: "https://mangadex.org/title/manga-2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog search = %+v, want %+v", got, want)
	}
}

func TestComickCatalogSearchReturnsTitleSlugs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.0/search" || r.URL.Query().Get("q") != "One Piece" {
			t.Errorf("search request = %s, want Comick search for One Piece", r.URL.String())
		}
		if r.URL.Query().Get("type") != "comic" || r.URL.Query().Get("limit") != "100" {
			t.Errorf("search filters = %s, want type=comic and limit=100", r.URL.RawQuery)
		}
		if r.Header.Get("Referer") != "https://comick.dev/" {
			t.Errorf("Referer = %q, want https://comick.dev/", r.Header.Get("Referer"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `[
			{"hid":"stable-1","slug":"02-one-piece","title":"One Piece"},
			{"hid":"stable-2","slug":"02-one-piece-digital-colored-comics","title":"One Piece (Official Colored)"},
			{"hid":"duplicate","slug":"02-one-piece","title":"Duplicate title"},
			{"hid":"missing-slug","slug":"","title":"Missing slug"},
			{"hid":"missing-title","slug":"no-title","title":" "}
		]`)
	}))
	defer server.Close()

	connector := comicKConnector{catalogAPIURL: server.URL}
	got, err := connector.SearchManga(context.Background(), server.Client(), " One Piece ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{
		{ID: "stable-1", Title: "One Piece", URL: "https://comick.dev/comic/02-one-piece?hid=stable-1"},
		{ID: "stable-2", Title: "One Piece (Official Colored)", URL: "https://comick.dev/comic/02-one-piece-digital-colored-comics?hid=stable-2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Comick catalog results = %+v, want %+v", got, want)
	}
	if !supportsCatalogSearch(NewConnectors()["comick"]) {
		t.Fatal("Comick should be advertised as supporting catalog search")
	}
	if _, err := connector.SearchManga(context.Background(), server.Client(), "  "); err == nil {
		t.Fatal("empty Comick search query should be rejected")
	}
}

func TestComickListChaptersResolvesLegacySlugToHID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/search":
			if r.URL.Query().Get("q") != "one-piece" {
				t.Errorf("slug lookup query = %q, want one-piece", r.URL.Query().Get("q"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"hid":"stable01","slug":"00-one-piece","title":"One Piece"}]`)
		case "/comic/stable01/chapters":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("page") == "1" {
				_, _ = fmt.Fprint(w, `{"chapters":[{"hid":"chapter01","vol":"1","chap":"1","lang":"en"}]}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"chapters":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := comicKConnector{apiURL: server.URL, catalogAPIURL: server.URL}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{MangaID: "one-piece", Title: "One Piece"})
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "chapter01" || chapters[0].Language != "en" {
		t.Fatalf("ListChapters() = %+v, want one English chapter resolved through stable HID", chapters)
	}
}

func TestComickLegacySlugPrefersExactOverSequencePrefixedSlug(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/search":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"hid":"stable01","slug":"00-one-piece","title":"One Piece (numbered)"},{"hid":"exact001","slug":"one-piece","title":"One Piece"}]`)
		case "/comic/exact001/chapters":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"chapters":[]}`)
		case "/comic/stable01/chapters":
			t.Error("resolver selected a sequence-prefixed slug before the exact slug")
			http.Error(w, "wrong HID", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := comicKConnector{apiURL: server.URL, catalogAPIURL: server.URL}
	if _, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{MangaID: "one-piece", Title: "One Piece"}); err != nil {
		t.Fatal(err)
	}
}

func TestComickUsesOfficialDevDomains(t *testing.T) {
	connector, ok := NewConnectors()["comick"].(comicKConnector)
	if !ok {
		t.Fatal("Comick connector has an unexpected implementation")
	}
	if connector.apiURL != "https://api.comick.dev" {
		t.Errorf("Comick chapter API = %q, want https://api.comick.dev", connector.apiURL)
	}
	if connector.catalogAPIURL != "https://api.comick.dev" {
		t.Errorf("Comick catalog API = %q, want https://api.comick.dev", connector.catalogAPIURL)
	}
	if baseURL, _ := connectorSourceMetadata(connector); baseURL != "https://comick.dev" {
		t.Errorf("Comick source URL = %q, want https://comick.dev", baseURL)
	}
}

func TestAsuraCatalogSearchUsesPublicSearchAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("q")
		if r.URL.Path != "/api/search" || (query != "Magokoro & Scramble" && query != "No Results") {
			t.Errorf("search request = %s, want the encoded search query", r.URL.String())
		}
		if r.Header.Get("User-Agent") != asuraCatalogUserAgent {
			t.Errorf("User-Agent = %q, want browser user agent", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("Origin") != "https://asurascans.com" || r.Header.Get("Referer") != "https://asurascans.com/comics/" {
			t.Errorf("navigation headers = Origin %q, Referer %q", r.Header.Get("Origin"), r.Header.Get("Referer"))
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("q") == "No Results" {
			_, _ = fmt.Fprint(w, `{"data":null,"meta":{"per_page":20}}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"data":[
			{"id":1,"title":" Magokoro Scramble! ","public_url":"/comics/magokoro-scramble-ce13e3a9"},
			{"id":2,"title":"Duplicate URL","public_url":"/comics/magokoro-scramble-ce13e3a9"},
			{"id":3,"title":"External","public_url":"https://outside.example/comics/external"},
			{"id":4,"title":"Not a title page","public_url":"/s/4"},
			{"id":5,"title":"" ,"public_url":"/comics/no-title"}
		]}`)
	}))
	defer server.Close()

	client := &http.Client{Transport: testHTTPHostRewrite{
		host:   "api.asurascans.com",
		target: server.URL,
		base:   http.DefaultTransport,
	}}
	connector := NewConnectors()["asurascans"]
	got, err := connector.(mangaCatalogSearcher).SearchManga(context.Background(), client, " Magokoro & Scramble ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{{
		ID:    "https://asurascans.com/comics/magokoro-scramble-ce13e3a9",
		Title: "Magokoro Scramble!",
		URL:   "https://asurascans.com/comics/magokoro-scramble-ce13e3a9",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Asura catalog results = %+v, want %+v", got, want)
	}
	got, err = connector.(mangaCatalogSearcher).SearchManga(context.Background(), client, "No Results")
	if err != nil || len(got) != 0 {
		t.Fatalf("empty Asura search = %+v, %v; want no results and no error", got, err)
	}
}

func TestWordPressCatalogSearchReturnsTitlePagesOnly(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.URL.Query().Get("s") != "Alpha Story" || r.URL.Query().Get("post_type") != "wp-manga" {
			t.Errorf("search request = %s %s, want WordPress manga search", r.Method, r.URL.String())
		}
		if r.Header.Get("Referer") != server.URL {
			t.Errorf("Referer = %q, want %q", r.Header.Get("Referer"), server.URL)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<html><body>
			<div class="c-tabs-item__content"><h3 class="h4"><a href="/manga/alpha-story/">Alpha Story</a></h3>
				<a href="/manga/alpha-story/chapter-1/">Chapter 1</a></div>
			<div class="c-tabs-item__content"><h3 class="h4"><a href="/manga/beta-story/">Beta Story</a></h3></div>
			<a href="https://outside.example/manga/ignored/">Ignored external result</a>
		</body></html>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "mangaread", base: server.URL, kind: "wordpress", defaultLanguage: "en"}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Alpha Story ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{
		{ID: server.URL + "/manga/alpha-story/", Title: "Alpha Story", URL: server.URL + "/manga/alpha-story/"},
		{ID: server.URL + "/manga/beta-story/", Title: "Beta Story", URL: server.URL + "/manga/beta-story/"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog search = %+v, want %+v", got, want)
	}
}

func TestKomikuCatalogSearchFollowsDeferredResultsEndpoint(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			if r.URL.Query().Get("s") != "Alpha Story" || r.URL.Query().Get("post_type") != "manga" {
				t.Errorf("search request = %s, want Komiku manga search", r.URL.String())
			}
			_, _ = fmt.Fprintf(w, `<span hx-get="%s/active?format=html"></span><span hx-get="%s/results?s=Alpha+Story&amp;post_type=manga"></span>`, server.URL, server.URL)
		case "/results":
			if r.URL.Query().Get("s") != "Alpha Story" || r.URL.Query().Get("post_type") != "manga" {
				t.Errorf("deferred results request = %s, want Komiku result query", r.URL.String())
			}
			_, _ = fmt.Fprint(w, `<div class="kan"><a href="/manga/alpha/"><h3>Alpha Story</h3></a><a href="/alpha-chapter-1/">Chapter 1</a></div>`)
		default:
			t.Errorf("unexpected Komiku request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "komiku", base: server.URL, kind: "komiku", defaultLanguage: "id"}
	got, err := connector.SearchManga(context.Background(), server.Client(), "Alpha Story")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{{ID: server.URL + "/manga/alpha/", Title: "Alpha Story", URL: server.URL + "/manga/alpha/"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog results = %+v, want %+v", got, want)
	}
}

func TestKomikIndoMirrorResultCanonicalizesToIndexedHost(t *testing.T) {
	base, err := url.Parse("https://komikindo.id/")
	if err != nil {
		t.Fatal(err)
	}
	result, err := url.Parse("https://komikindo.ch/komik/alpha-story/")
	if err != nil {
		t.Fatal(err)
	}
	if !sourceHostMatches("komikindoid", base.Hostname(), result.Hostname()) {
		t.Fatal("KomikIndo .ch mirror should be accepted for the .id connector")
	}
	canonicalizeSourceAlias("komikindoid", base, result)
	if result.Host != base.Host {
		t.Fatalf("canonical KomikIndo host = %q, want %q", result.Host, base.Host)
	}
}

func TestKomaScansCatalogSearchUsesJSONAPIAndOnlySeriesLinks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/search/series" || r.URL.Query().Get("q") != "Alpha Story" || r.URL.Query().Get("locale") != "en" {
			t.Errorf("search request = %s, want /api/search/series?q=Alpha+Story&locale=en", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"items":[{"slug":"alpha-story","title":"Alpha Story","href":"/en/series/alpha-story"},{"slug":"offsite","title":"Offsite","href":"https://example.org/en/series/offsite"},{"slug":"chapter","title":"Chapter","href":"/en/read/alpha-story/chapter-1"}]}`)
	}))
	defer server.Close()

	connector := siteConnector{id: "komascans", base: server.URL, kind: "komascans", defaultLanguage: "en"}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Alpha Story ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{{ID: server.URL + "/en/series/alpha-story", Title: "Alpha Story", URL: server.URL + "/en/series/alpha-story"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog results = %+v, want %+v", got, want)
	}
}

func TestMangaBatCatalogSearchEstablishesSessionAndReturnsSearchTitleLinks(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "manga_session", Value: "ready", Path: "/"})
			_, _ = fmt.Fprint(w, `<html><body>home</body></html>`)
		case "/search/story/Alpha Story":
			if cookie, err := r.Cookie("manga_session"); err != nil || cookie.Value != "ready" {
				t.Errorf("search session cookie = %v, want manga_session=ready", err)
				http.Error(w, "session cookie missing", http.StatusForbidden)
				return
			}
			if r.Header.Get("Referer") != server.URL+"/" {
				t.Errorf("search Referer = %q, want %q", r.Header.Get("Referer"), server.URL+"/")
				http.Error(w, "referer missing", http.StatusForbidden)
				return
			}
			_, _ = fmt.Fprint(w, `<html><body>
				<div class="slide-caption"><h3><a href="/manga/latest">Latest title</a></h3></div>
				<div class="panel_story_list">
				  <div class="story_item"><h3 class="story_name"><a href="/manga/alpha-story">Alpha Story</a></h3><a href="/manga/alpha-story/chapter-1">Chapter 1</a></div>
				  <div class="story_item"><h3 class="story_name"><a href="https://outside.example/manga/alpha">Offsite</a></h3></div>
				</div>
			</body></html>`)
		default:
			t.Errorf("unexpected MangaBat request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "mangabat", base: server.URL, kind: "mangabat", defaultLanguage: "en"}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Alpha Story ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{{ID: server.URL + "/manga/alpha-story", Title: "Alpha Story", URL: server.URL + "/manga/alpha-story"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog results = %+v, want %+v", got, want)
	}
}

func TestAdditionalSiteCatalogSearchAdapters(t *testing.T) {
	tests := []struct {
		name       string
		kind       string
		path       string
		queryKey   string
		queryValue string
		html       string
	}{
		{
			name: "MangaHere", kind: "mangahere", path: "/search", queryKey: "name", queryValue: "Alpha Story",
			html: `<ul><li><p class="manga-list-4-item-title"><a href="/manga/alpha-story/" title="Alpha Story">Alpha Story</a></p><a href="/manga/alpha-story/c001/">Chapter 1</a></li></ul>`,
		},
		{
			name: "MangaTown", kind: "mangatown", path: "/search", queryKey: "name", queryValue: "Alpha Story",
			html: `<ul class="manga_pic_list"><li><p class="title"><a href="/manga/alpha-story/">Alpha Story</a></p><a href="/manga/alpha-story/c001/">Chapter 1</a></li></ul>`,
		},
		{
			name: "MangaKatana", kind: "mangakatana", path: "/", queryKey: "search", queryValue: "Alpha Story",
			html: `<div id="book_list"><section><h3><a href="/manga/alpha-story.123">Alpha Story</a></h3><a href="/chapter/alpha-story.123">Chapter 1</a></section></div><aside><h3><a href="/manga/unrelated.456">Unrelated Hot Manga</a></h3></aside>`,
		},
		{
			name: "XComic", kind: "xcomic", path: "/search", queryKey: "keyword", queryValue: "Alpha Story",
			html: `<div><a href="/title/alpha">Alpha Story</a><a href="/title/alpha"><img alt="Alpha Story"></a><a href="/chapter/alpha-1">Chapter 1</a></div>`,
		},
		{
			name: "Xoxocomic", kind: "xoxocomic", path: "/search-comic", queryKey: "keyword", queryValue: "Alpha Story",
			html: `<div class="items"><div class="item"><figcaption><h3><a class="jtip" href="/comic/alpha-story">Alpha Story</a></h3><ul><li class="chapter"><a href="/comic/alpha-story/issue-1">Issue #1</a></li></ul></figcaption></div></div>`,
		},
		{
			name: "MangaFreak", kind: "mangafreak", path: "/Find/alpha story",
			html: `<div><a href="/Manga/alpha_story"><img src="/cover.jpg"></a><a href="/Manga/alpha_story">Alpha Story</a></div>`,
		},
		{
			name: "Mgeko", kind: "mangaraw", path: "/search/", queryKey: "search", queryValue: "Alpha Story",
			html: `<div><a href="/manga/alpha-story/" title="Alpha Story"><img alt="Alpha Story"></a><a href="/manga/alpha-story/">Alpha Story</a></div>`,
		},
		{
			name: "MangaDot", kind: "mangadot", path: "/search", queryKey: "search", queryValue: "Alpha Story",
			html: `<a class="group flex flex-col" href="/manga/118"><span data-tl-en="">Alpha Story</span><span data-tl-show="na">別名</span></a><a class="group" href="/chapter/1">Chapter 1</a><a href="/manga/not-numeric">Ignored slug</a>`,
		},
		{
			name: "Webtoon", kind: "webtoon", path: "/en/search", queryKey: "keyword", queryValue: "Alpha Story",
			html: `<li><a class="link _card_item" href="/en/action/alpha-story/list?title_no=123"><div class="info_text"><strong class="title">Alpha Story</strong></div></a></li>`,
		},
		{
			name: "Komikindo", kind: "mangastream", path: "/", queryKey: "s", queryValue: "Alpha Story",
			html: `<div class="animepost"><div class="bigors"><div class="tt"><h3><a href="/komik/alpha-story/">Alpha Story</a></h3></div></div><a href="/alpha-story-chapter-1/">Chapter 1</a></div>`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.path || r.URL.Query().Get(test.queryKey) != test.queryValue {
					t.Errorf("search request = %s, want %s?%s=%s", r.URL.String(), test.path, test.queryKey, test.queryValue)
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = fmt.Fprint(w, `<html><body>`+test.html+`</body></html>`)
			}))
			defer server.Close()

			connector := siteConnector{id: strings.ToLower(test.name), base: server.URL, kind: test.kind}
			got, err := connector.SearchManga(context.Background(), server.Client(), " Alpha Story ")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Title != "Alpha Story" || got[0].URL == "" || got[0].ID != got[0].URL {
				t.Fatalf("catalog results = %+v, want one title page", got)
			}
			if test.kind == "webtoon" && got[0].URL != server.URL+"/en/action/alpha-story/list?title_no=123" {
				t.Fatalf("Webtoon result URL = %q, want title_no query preserved", got[0].URL)
			}
			if test.kind == "xoxocomic" && got[0].URL != server.URL+"/comic/alpha-story" {
				t.Fatalf("Xoxocomic result URL = %q, want the title URL without its chapter", got[0].URL)
			}
		})
	}
}

func TestOnlySearchableSourcesAdvertiseCatalogSearch(t *testing.T) {
	searchable := map[string]bool{}
	for _, source := range AvailableSources() {
		searchable[source.ID] = source.Searchable
	}
	if !searchable["mangadex"] {
		t.Fatal("MangaDex should advertise catalog search")
	}
	for _, connector := range []string{"mangaread", "kissmangain", "mangahere", "mangatown", "mangakatana", "xcomic", "xcomicme", "xoxocomic", "ocecomic", "komascans", "mangabat", "mangafreak", "mangaraw", "komiku", "webtoon", "komikindo", "komikindoid", "komikcast", "nexustoon", "roliascan", "asurascans", "mangadot", "zazamanga", "lonerlife", "mangauno", "nhentai"} {
		if !searchable[connector] {
			t.Errorf("%s should advertise its catalog search adapter", connector)
		}
	}
	if !searchable["komiku"] {
		t.Fatal("Komiku should advertise its catalog search adapter")
	}
}

func TestComicEaselCatalogSearchReturnsOneSeriesForChapterResults(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.URL.Query().Get("s") != "Loner Life" {
			t.Errorf("search request = %s, want /?s=Loner+Life", r.URL.String())
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<html><body>
			<article><a rel="bookmark" href="%s/manga/hitoribocchi-no-isekai-kouryaku-chapter-344/">Hitoribocchi no Isekai Kouryaku Chapter 344</a></article>
			<article><a rel="bookmark" href="%s/manga/hitoribocchi-no-isekai-kouryaku-chapter-343/">Hitoribocchi no Isekai Kouryaku Chapter 343</a></article>
			<article><a rel="bookmark" href="%s/manga/other-series-chapter-1/">Unrelated Series Chapter 1</a></article>
			<a href="%s/manga/hitoribocchi-no-isekai-kouryaku/">Series archive</a>
		</body></html>`, server.URL, server.URL, server.URL, server.URL)
	}))
	defer server.Close()

	connector := NewConnectors()["lonerlife"].(siteConnector)
	connector.base = server.URL
	got, err := connector.SearchManga(context.Background(), server.Client(), " Loner Life ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{{
		ID:    "hitoribocchi-no-isekai-kouryaku",
		Title: "Loner Life in Another World",
		URL:   server.URL + "/manga/hitoribocchi-no-isekai-kouryaku-chapter-344/",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Comic Easel catalog search = %+v, want %+v", got, want)
	}
}

func TestZazaMangaCatalogSearchUsesItsMadaraTitleCard(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("s") != "Loner Life in Another World" || r.URL.Query().Get("post_type") != "wp-manga" {
			t.Errorf("search request = %s; want WordPress manga search", r.URL.String())
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<div role="tabpanel" class="c-tabs-item"><div class="post-title font-title"><a href="/manga/loner-life-in-another-world">Loner Life in Another World</a></div></div><a href="/manga/loner-life-in-another-world/chapter-57-1">Chapter 57.1</a>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "zazamanga", base: server.URL, kind: "wordpress", defaultLanguage: "en"}
	results, err := connector.SearchManga(context.Background(), server.Client(), "Loner Life in Another World")
	if err != nil {
		t.Fatal(err)
	}
	wantURL := server.URL + "/manga/loner-life-in-another-world"
	if len(results) != 1 || results[0].Title != "Loner Life in Another World" || results[0].URL != wantURL {
		t.Fatalf("ZazaManga search = %+v; want one exact title result", results)
	}
}

func TestDynastyCatalogSearchReturnsSeriesOnly(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.URL.Query().Get("q") != "Yotsuba & Touhou" {
			t.Errorf("search request = %s, want Dynasty search for Yotsuba & Touhou", r.URL.String())
		}
		if r.Header.Get("Referer") != server.URL {
			t.Errorf("search Referer = %q, want %q", r.Header.Get("Referer"), server.URL)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<dl class="chapter-list">
			<dd><a class="name" href="/series/suwakoto">Suwakoto!</a></dd>
			<dd><a class="name" href="/chapters/suwakoto_ch01">Suwakoto! ch01</a></dd>
			<dd><a class="name" href="/doujins/touhou_project">Touhou Project Doujin</a></dd>
			<dd><a class="name" href="/series/alpha_story">Alpha &amp; Story</a></dd>
			<dd><a class="name" href="/series/suwakoto">Duplicate</a></dd>
			<dd><a class="name" href="https://outside.example/series/external">External</a></dd>
		</dl>`)
	}))
	defer server.Close()

	connector := NewConnectors()["dynasty"].(siteConnector)
	connector.base = server.URL
	if !supportsCatalogSearch(connector) {
		t.Fatal("Dynasty should be advertised as supporting catalog search")
	}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Yotsuba & Touhou ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{
		{ID: server.URL + "/series/alpha_story", Title: "Alpha & Story", URL: server.URL + "/series/alpha_story"},
		{ID: server.URL + "/series/suwakoto", Title: "Suwakoto!", URL: server.URL + "/series/suwakoto"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Dynasty catalog results = %+v, want %+v", got, want)
	}
}

func TestNHentaiCatalogSearchReturnsUniqueGalleryTitles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/search" || r.URL.Query().Get("query") != "Conception Colosseum" {
			t.Errorf("search request = %s, want nHentai search for Conception Colosseum", r.URL.String())
		}
		if r.URL.Query().Get("page") != "1" {
			t.Errorf("search page = %q, want 1", r.URL.Query().Get("page"))
		}
		if r.Header.Get("User-Agent") != nhentaiUserAgent {
			t.Errorf("User-Agent = %q, want %q", r.Header.Get("User-Agent"), nhentaiUserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"result":[
			{"id":243038,"english_title":"[Motsu Aki] Conception Colosseum! 1 [English]","japanese_title":"種付けコロシアム！ 1","num_pages":31},
			{"id":254696,"english_title":"[Motsu Aki] Conception Colosseum! 2 [English]","japanese_title":"種付けコロシアム！ 2","num_pages":30},
			{"id":243038,"english_title":"Duplicate result","japanese_title":"Duplicate","num_pages":31},
			{"id":0,"english_title":"Invalid gallery","japanese_title":"Invalid","num_pages":1},
			{"id":987654,"english_title":"  ","japanese_title":"Fallback title","num_pages":12}
		],"num_pages":1,"per_page":25,"total":4}`)
	}))
	defer server.Close()

	connector := &nhentaiConnector{base: server.URL}
	if !supportsCatalogSearch(connector) {
		t.Fatal("nHentai should be advertised as supporting catalog search")
	}
	got, err := connector.SearchManga(context.Background(), server.Client(), " Conception Colosseum ")
	if err != nil {
		t.Fatal(err)
	}
	want := []CatalogManga{
		{ID: "243038", Title: "[Motsu Aki] Conception Colosseum! 1 [English]", URL: server.URL + "/g/243038/"},
		{ID: "254696", Title: "[Motsu Aki] Conception Colosseum! 2 [English]", URL: server.URL + "/g/254696/"},
		{ID: "987654", Title: "Fallback title", URL: server.URL + "/g/987654/"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nHentai catalog results = %+v, want %+v", got, want)
	}
	if _, err := connector.SearchManga(context.Background(), server.Client(), "  "); err == nil {
		t.Fatal("empty nHentai catalog query should fail")
	}
}
