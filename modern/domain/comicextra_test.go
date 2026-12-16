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

func TestComicExtraReportsJavaScriptInterstitial(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/comic/animosity" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<html><head><title>Loading...</title></head><body><script>window.location.replace('/comic/animosity?js=token')</script></body></html>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "comicextra", base: server.URL, kind: "comicextra", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "comicextra", MangaID: "/comic/animosity", Title: "Animosity"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err == nil || !strings.Contains(err.Error(), "JavaScript redirect interstitial") {
		t.Fatalf("ListChapters error = %v; want a JavaScript redirect interstitial error", err)
	}
	if len(chapters) != 0 {
		t.Fatalf("chapters = %+v; want no parsed chapters from an interstitial", chapters)
	}
}
