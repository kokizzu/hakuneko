package domain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestDynastyBookmarkFromURLAndReadsEnglishChaptersAndPages(t *testing.T) {
	bookmark, err := BookmarkFromURL("https://dynasty-scans.com/series/underground_colosseum_sen")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Connector != "dynasty" || bookmark.MangaID != "https://dynasty-scans.com/series/underground_colosseum_sen" {
		t.Fatalf("bookmark = %+v; want Dynasty series URL", bookmark)
	}
	if bookmark.Title != "Underground Colosseum Sen" {
		t.Fatalf("bookmark title = %q; want title-cased series name", bookmark.Title)
	}
	if _, err := BookmarkFromURL("https://dynasty-scans.com/chapters/underground_colosseum_sen_ch01"); err == nil {
		t.Fatal("BookmarkFromURL accepted a chapter URL as a manga series")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/series/underground_colosseum_sen":
			_, _ = w.Write([]byte(`<h2 class="tag-title"><b>Underground Colosseum Sen</b></h2><div class="tag-tags"><a href="/tags/ryona">Ryona</a><a href="/tags/yuri">Yuri</a></div><dl class="chapter-list"><dd><a class="name" href="/chapters/underground_colosseum_sen_ch01">Chapter 1</a></dd><dd><a class="name" href="/chapters/underground_colosseum_sen_ch02">Chapter 2</a></dd></dl>`))
		case "/chapters/underground_colosseum_sen_ch01":
			_, _ = w.Write([]byte(`<script>var pages = [{"image":"/system/releases/000/019/599/sen1_001.webp","name":"001","width":1000,"height":1399},{"image":"/system/releases/000/019/599/sen1_002.webp","name":"002","width":1000,"height":1399}];</script>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	registered, ok := NewConnectors()["dynasty"]
	if !ok {
		t.Fatal("Dynasty connector is not registered")
	}
	connector, ok := registered.(siteConnector)
	if !ok {
		t.Fatalf("Dynasty connector type = %T; want siteConnector", registered)
	}
	connector.base = server.URL
	testBookmark := model.Bookmark{
		Connector: "dynasty",
		MangaID:   server.URL + "/series/underground_colosseum_sen",
		Title:     "Underground Colosseum Sen",
	}

	chapters, err := connector.ListChapters(context.Background(), server.Client(), testBookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 1" || chapters[1].Title != "Chapter 2" {
		t.Fatalf("chapters = %+v; want both listed chapters", chapters)
	}
	for _, chapter := range chapters {
		if chapter.Language != "en" || chapter.MangaTitle != "Underground Colosseum Sen" {
			t.Errorf("chapter metadata = %+v; want English series metadata", chapter)
		}
		if len(chapter.MangaTags) != 2 || chapter.MangaTags[0] != "Ryona" || chapter.MangaTags[1] != "Yuri" {
			t.Errorf("chapter tags = %v; want Ryona and Yuri", chapter.MangaTags)
		}
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	wantReferer := server.URL + "/chapters/underground_colosseum_sen_ch01"
	if len(pages) != 2 || pages[0].URL != server.URL+"/system/releases/000/019/599/sen1_001.webp" || pages[1].URL != server.URL+"/system/releases/000/019/599/sen1_002.webp" {
		t.Fatalf("pages = %+v; want both listed WebP pages", pages)
	}
	if pages[0].Referer != wantReferer || pages[1].Referer != wantReferer {
		t.Fatalf("page referrers = %q and %q; want chapter URL", pages[0].Referer, pages[1].Referer)
	}
}
