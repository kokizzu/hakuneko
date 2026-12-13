package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
)

func TestMangaKatanaMetadataIgnoresGlobalGenreNavigation(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<html><body>
		<ul id="navbar-mobile"><li><a>Genres</a><ul class="sub-menu genres">
			<li><a href="/genre/loli"><h3>Loli</h3></a></li>
			<li><a href="/genre/shota"><h3>Shota</h3></a></li>
			<li><a href="/genre/school-life"><h3>School Life</h3></a></li>
		</ul></li></ul>
		<div class="info">
			<h1 class="heading">The Rising Of The Vibrator Hero</h1>
			<ul class="meta d-table"><li class="d-row-small">
				<div class="label">Genres:</div><div class="value"><div class="genres">
					<a href="/genre/seinen">Seinen</a><a href="/genre/reincarnation">Reincarnation</a>
					<a href="/genre/isekai">Isekai</a><a href="/genre/fantasy">Fantasy</a>
					<a href="/genre/adult">Adult</a><a href="/genre/erotica">Erotica</a>
				</div></div>
			</li></ul>
		</div>
	</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	title, tags := mangaKatanaMetadataFromHTML(doc, "fallback")
	want := []string{"Adult", "Erotica", "Fantasy", "Isekai", "Reincarnation", "Seinen"}
	if title != "The Rising Of The Vibrator Hero" || strings.Join(tags, "|") != strings.Join(want, "|") {
		t.Fatalf("MangaKatana metadata = title %q tags %v, want title %q tags %v", title, tags, "The Rising Of The Vibrator Hero", want)
	}
}

func TestMangaKatanaAdapterReadsScriptImageURLsAndIgnoresPlaceholders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/example/c1" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<div id="imgs" data-pages="2"><div class="wrap_img"><img data-src="#"></div><div class="wrap_img"><img data-src="#"></div></div><script>var thzq=['/token/0.jpg','https://cdn.example/1.webp','/token/0.jpg'];</script>`)
	}))
	defer server.Close()

	chapterURL := server.URL + "/manga/example/c1"
	connector := siteConnector{id: "mangakatana", base: server.URL, kind: "mangakatana"}
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: chapterURL})
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{
		{URL: server.URL + "/token/0.jpg", Referer: chapterURL},
		{URL: "https://cdn.example/1.webp", Referer: chapterURL},
	}
	if len(pages) != len(want) {
		t.Fatalf("pages = %+v, want %d script image URLs", pages, len(want))
	}
	for index := range want {
		if pages[index] != want[index] {
			t.Fatalf("page %d = %+v, want %+v", index+1, pages[index], want[index])
		}
	}
}

func TestMangaKatanaCurrentSiteLoadsAllChapterBatchesAndReaderImages(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/infinite-leveling-murim":
			_, _ = fmt.Fprint(w, `<html><head><script type="application/ld+json">{"@type":"Book","name":"Infinite Leveling: Murim","genre":["Action","Shounen","Fantasy","Adventure","Martial Arts","Comedy","Historical"]}</script></head><body><nav><a href="/genre/action">Action</a><a href="/genre/animals">Animals</a></nav><h1>Infinite Leveling: Murim</h1><div class="genres-content"><a href="/genre/action">Action</a></div><section id="chapterlist" class="panel-manga-chapter m-list" data-chapters-url="/manga/infinite-leveling-murim/chapters"><ul class="chapter-list-item" data-code="EN" data-offset="1" data-total="2" data-has-more="true"><li><a class="chapter-name" href="/read/infinite-leveling-murim/en/chapter-2">Chapter 2</a></li></ul></section></body></html>`)
		case "/manga/infinite-leveling-murim/chapters":
			if r.URL.Query().Get("lang") != "EN" || r.URL.Query().Get("offset") != "1" {
				t.Errorf("chapter batch query = %v, want lang=EN offset=1", r.URL.Query())
			}
			if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
				t.Errorf("X-Requested-With = %q, want XMLHttpRequest", r.Header.Get("X-Requested-With"))
			}
			_, _ = fmt.Fprint(w, `<span class="chapter-batch-meta" data-has-more="false" data-next-offset="2" data-total="2"></span><li><a class="chapter-name" href="/read/infinite-leveling-murim/en/chapter-1">Chapter 1</a></li>`)
		case "/read/infinite-leveling-murim/en/chapter-2":
			_, _ = fmt.Fprintf(w, `<main class="chapter-reader"><figure><img class="chapter-page-img" src="%s/images/2.webp"></figure></main>`, server.URL)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "mangakatana", base: server.URL, kind: "mangakatana", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangakatana", MangaID: server.URL + "/manga/infinite-leveling-murim", Title: "Infinite Leveling: Murim"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 2" || chapters[1].Title != "Chapter 1" {
		t.Fatalf("chapters = %+v, want both initial and paginated chapters", chapters)
	}
	wantTags := []string{"Action", "Adventure", "Comedy", "Fantasy", "Historical", "Martial Arts", "Shounen"}
	if chapters[0].Language != "en" || chapters[0].MangaTitle != "Infinite Leveling: Murim" || strings.Join(chapters[0].MangaTags, ",") != strings.Join(wantTags, ",") {
		t.Fatalf("chapter metadata = %+v, want English chapter and manga title", chapters[0])
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != server.URL+"/images/2.webp" {
		t.Fatalf("pages = %+v, want the current reader's chapter-page-img", pages)
	}
}

func TestMangaKatanaURLPreservesExplicitMirrorAndLegacyHost(t *testing.T) {
	cases := []struct {
		base  string
		input string
		want  string
	}{
		{"https://mangakatana.com", "https://mangakatana.com/read/example/en/chapter-1", "https://mangakatana.com/read/example/en/chapter-1"},
		{"https://mangakatana.com", "https://mangakatana.live/read/example/en/chapter-1", "https://mangakatana.live/read/example/en/chapter-1"},
		{"https://mangakatana.com", "https://mangakatana.one/read/example/en/chapter-1", "https://mangakatana.one/read/example/en/chapter-1"},
		{"https://mangakatana.one", "https://mangakatana.com/read/example/en/chapter-1", "https://mangakatana.one/read/example/en/chapter-1"},
	}
	for _, test := range cases {
		got, err := mangaKatanaURL(test.base, test.input)
		if err != nil {
			t.Fatal(err)
		}
		if got != test.want {
			t.Errorf("mangaKatanaURL(%q, %q) = %q, want %q", test.base, test.input, got, test.want)
		}
	}
}

func TestHentai2ReadAdapterReadsInertiaChaptersAndReaderPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/series/alpha":
			_, _ = fmt.Fprint(w, `<script data-page="app">{"props":{"chapters":[{"number":"2","title":"Second","url":"/chapter/2"}]}}</script>`)
		case "/chapter/2":
			_, _ = fmt.Fprint(w, `<script data-page="app">{"props":{"images":["//cdn.example/1.webp","https://cdn.example/2.webp"],"avif":["https://duplicate.example/1.avif"]}}</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := hentai2ReadConnector{base: "http://hentai2read.example"}
	bookmark := model.Bookmark{Connector: "hentai2read", MangaID: "/series/alpha", Title: "Alpha"}
	client := testHTTPClient(server)
	chapters, err := connector.ListChapters(context.Background(), client, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "http://hentai2read.example/chapter/2" || chapters[0].Title != "Ch. 2 - Second" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), client, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "http://cdn.example/1.webp" || pages[1].URL != "https://cdn.example/2.webp" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestMangaHubAdapterRefreshesAccessKeyAndReadsChaptersAndPages(t *testing.T) {
	var server *httptest.Server
	homepageRequests := 0
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			homepageRequests++
			http.SetCookie(w, &http.Cookie{Name: "mhub_access", Value: "fixture-key"})
			_, _ = fmt.Fprint(w, `<html>home</html>`)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			http.NotFound(w, r)
			return
		}
		if accessKey := r.Header.Get("X-Mhub-Access"); accessKey != "fixture-key" {
			t.Errorf("x-mhub-access = %q, want cookie value fixture-key", accessKey)
		}
		if r.Header.Get("X-User-Agent") == "" || r.Header.Get("Origin") != server.URL {
			t.Errorf("MangaHub browser headers missing: x-user-agent=%q origin=%q", r.Header.Get("X-User-Agent"), r.Header.Get("Origin"))
		}
		var request struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if !strings.Contains(request.Query, "x: mn01") {
			t.Errorf("GraphQL query did not include MangaHub source identifier: %s", request.Query)
		}
		if strings.Contains(request.Query, "chapters {") {
			_, _ = fmt.Fprint(w, `{"data":{"manga":{"chapters":[{"id":4,"number":4,"title":"First Light"}]}}}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"data":{"chapter":{"pages":"{\"i\":[\"1.jpg\",\"2.jpg\"],\"p\":\"/comic/\"}"}}}`)
	}))
	defer server.Close()
	connector := mangaHubConnector{base: server.URL, apiURL: server.URL + "/graphql", cdnBase: "https://imgx.example", path: "mn01", access: &mangaHubAccessState{}}
	bookmark := model.Bookmark{Connector: "mangakakalotfun", MangaID: "astro-king", Title: "Astro King"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "Ch. 4 - First Light" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://imgx.example/comic/1.jpg" || pages[1].URL != "https://imgx.example/comic/2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
	if homepageRequests != 1 {
		t.Fatalf("MangaHub homepage requests = %d, want cached cookie fetched once", homepageRequests)
	}
}

func TestTsuminoAdapterLoadsReaderAndBuildsPageURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Book/Info/19740":
			_, _ = fmt.Fprint(w, `<div class="book-line"><a id="btnReadOnline" href="/Read/View/19740">Read</a></div>`)
		case "/Read/View/19740":
			_, _ = fmt.Fprint(w, `<div id="image-container" data-opt="2468" data-url="/Read/Load" data-obj="/Read/Image"></div>`)
		case "/Read/Load":
			if r.URL.Query().Get("q") != "2468" {
				t.Errorf("loader query = %v", r.URL.Query())
			}
			_, _ = fmt.Fprint(w, `{"reader_page_total":2,"reader_page_urls":["page 1.jpg","page2.jpg"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := tsuminoConnector{base: "http://www.tsumino.com"}
	bookmark := model.Bookmark{Connector: "tsumino", MangaID: "19740", Title: "Alpha"}
	client := testHTTPClient(server)
	chapters, err := connector.ListChapters(context.Background(), client, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "http://www.tsumino.com/Read/View/19740" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), client, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "http://www.tsumino.com/Read/Image?name=page+1.jpg" || pages[1].URL != "http://www.tsumino.com/Read/Image?name=page2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestBatotoAdapterReadsLanguageFlagsAndAppItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/series/alpha":
			_, _ = fmt.Fprint(w, `<div class="episode-list"><div class="main"><div class="episode"><span class="flag-icon-id"></span><a class="visited" href="/chapter/id">Chapter 1</a></div><div class="episode"><span class="flag-icon-us"></span><a class="visited" href="/chapter/en">Chapter 2</a></div></div></div>`)
		case "/chapter/id":
			_, _ = fmt.Fprint(w, `<script>app.items = [{"src":"/images/1.jpg"},{"isrc":"https://cdn.example/2.jpg"}];</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := batotoConnector{base: "http://bato.to"}
	bookmark := model.Bookmark{Connector: "batoto", MangaID: "/series/alpha", Title: "Alpha"}
	client := testHTTPClient(server)
	chapters, err := connector.ListChapters(context.Background(), client, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].ID != "http://bato.to/chapter/id" || chapters[0].Language != "id" || chapters[1].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), client, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "http://bato.to/images/1.jpg" || pages[1].URL != "https://cdn.example/2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestBatotoAdapterFallsBackToChapterRoutes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/series/alpha" {
			_, _ = fmt.Fprint(w, `<div class="chapters"><a href="/chapter/123">Chapter 12</a></div>`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	connector := batotoConnector{base: "http://bato.to"}
	bookmark := model.Bookmark{Connector: "batoto", MangaID: "/series/alpha", Title: "Alpha"}
	chapters, err := connector.ListChapters(context.Background(), testHTTPClient(server), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "http://bato.to/chapter/123" || chapters[0].Title != "Chapter 12" {
		t.Fatalf("chapters = %+v", chapters)
	}
}

func TestSafeRemoteURLRejectsLocalTargets(t *testing.T) {
	for _, value := range []string{"http://127.0.0.1/admin", "http://localhost/private", "file:///etc/passwd"} {
		if _, err := safeRemoteURL("https://reader.example/", value); err == nil {
			t.Errorf("safeRemoteURL(%q) unexpectedly succeeded", value)
		}
	}
}

func testHTTPClient(server *httptest.Server) *http.Client {
	transport := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}}
	return &http.Client{Transport: transport}
}
