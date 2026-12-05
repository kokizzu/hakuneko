package domain

import "testing"

func TestR34PornBookmarkURLsUseWordPressConnector(t *testing.T) {
	connector, ok := NewConnectors()["r34porn"].(siteConnector)
	if !ok {
		t.Fatal("r34porn connector is not registered as a site connector")
	}
	if connector.base != "https://r34porn.net" || connector.kind != "wordpress" || connector.defaultLanguage != "en" {
		t.Fatalf("r34porn connector = %+v", connector)
	}
	cases := []struct {
		url   string
		title string
	}{
		{"https://r34porn.net/comics/azulas-secret-pre-fight-ritual/", "azulas secret pre fight ritual"},
		{"https://r34porn.net/comics/azulas-secret-pre-fight-ritual-2/", "azulas secret pre fight ritual 2"},
	}
	for _, test := range cases {
		bookmark, err := BookmarkFromURL(test.url)
		if err != nil {
			t.Fatalf("BookmarkFromURL(%q): %v", test.url, err)
		}
		if bookmark.Connector != "r34porn" || bookmark.MangaID != test.url || bookmark.Title != test.title {
			t.Errorf("bookmark = %+v; want r34porn title %q and URL %q", bookmark, test.title, test.url)
		}
	}
}
