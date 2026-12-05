package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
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

func TestOnlySearchableSourcesAdvertiseCatalogSearch(t *testing.T) {
	searchable := map[string]bool{}
	for _, source := range AvailableSources() {
		searchable[source.ID] = source.Searchable
	}
	if !searchable["mangadex"] {
		t.Fatal("MangaDex should advertise catalog search")
	}
	if searchable["komiku"] {
		t.Fatal("Komiku should not advertise a catalog search adapter that is not implemented")
	}
	if _, err := SearchMangaCatalog(context.Background(), "komiku", "title"); err == nil {
		t.Fatal("SearchMangaCatalog(komiku) should report that it is unsupported")
	}
}
