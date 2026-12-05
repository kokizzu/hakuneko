package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaHereChapterListUsesAdultCookieAndCurrentChapterSelector(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "isAdult=1" {
			t.Errorf("Cookie header = %q, want isAdult=1", r.Header.Get("Cookie"))
		}
		_, _ = fmt.Fprint(w, `<div id="chapterlist"><ul><li><a href="/manga/example/c002/">Chapter 2<span>new</span></a></li></ul></div>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "mangahere", base: server.URL, kind: "mangahere", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangahere", MangaID: "/manga/example/", Title: "Example"}
	chapters, err := connector.ListChapters(context.Background(), testHTTPClient(server), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != server.URL+"/manga/example/c002/" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
}
