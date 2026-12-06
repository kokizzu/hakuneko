package domain

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaDexResolvesLegacyNumericBookmarkByUniqueExactTitle(t *testing.T) {
	const mangaUUID = "961358c8-fc5b-45ce-b1ff-d349affae601"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != mangaDexUserAgent {
			t.Errorf("MangaDex User-Agent = %q, want identifying app agent %q", got, mangaDexUserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/manga":
			if got := r.URL.Query().Get("title"); got != "Manga Alpha" {
				t.Errorf("title search = %q, want exact bookmark title", got)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"` + mangaUUID + `","attributes":{"title":{"en":"Manga Alpha"},"altTitles":[]}}]}`))
		case "/manga/" + mangaUUID:
			_, _ = w.Write([]byte(`{"data":{"attributes":{"title":{"en":"Manga Alpha (Official)"},"tags":[{"attributes":{"name":{"en":"Adventure"}}},{"attributes":{"name":{"en":"Fantasy"}}}]}}}`))
		case "/chapter":
			if got := r.URL.Query().Get("manga"); got != mangaUUID {
				t.Errorf("chapter manga filter = %q, want resolved UUID", got)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"chapter-1","attributes":{"volume":"1","chapter":"1","title":"Opening","translatedLanguage":"en"},"relationships":[]}],"total":1}`))
		default:
			t.Errorf("unexpected MangaDex path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := mangaDexConnector{apiBase: server.URL}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{MangaID: "legacy-123", Title: "Manga Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "chapter-1" || chapters[0].Language != "en" {
		t.Fatalf("resolved chapters = %+v", chapters)
	}
	if chapters[0].MangaTitle != "Manga Alpha (Official)" || strings.Join(chapters[0].MangaTags, ",") != "Adventure,Fantasy" {
		t.Fatalf("resolved manga metadata = title %q tags %v", chapters[0].MangaTitle, chapters[0].MangaTags)
	}
}

func TestMangaDexResolvesLegacyNumericURLThroughMappingEndpoint(t *testing.T) {
	const mangaUUID = "961358c8-fc5b-45ce-b1ff-d349affae601"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != mangaDexUserAgent {
			t.Errorf("MangaDex User-Agent = %q, want identifying app agent %q", got, mangaDexUserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/legacy/mapping":
			if r.Method != http.MethodPost {
				t.Errorf("legacy mapping method = %q, want POST", r.Method)
			}
			if got := r.Header.Get("Content-Type"); got != "application/json" {
				t.Errorf("legacy mapping Content-Type = %q, want application/json", got)
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read legacy mapping request: %v", err)
			}
			if got := string(body); got != `{"type":"manga","ids":[22440]}` {
				t.Errorf("legacy mapping request = %s", got)
			}
			_, _ = w.Write([]byte(`{"data":[{"attributes":{"newId":"` + mangaUUID + `"}}]}`))
		case "/manga/" + mangaUUID:
			_, _ = w.Write([]byte(`{"data":{"attributes":{"title":{"en":"Manga Alpha"},"tags":[]}}}`))
		case "/chapter":
			if got := r.URL.Query().Get("manga"); got != mangaUUID {
				t.Errorf("chapter manga filter = %q, want resolved UUID", got)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"chapter-1","attributes":{"chapter":"1","translatedLanguage":"en"},"relationships":[]}],"total":1}`))
		default:
			t.Errorf("unexpected MangaDex path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := mangaDexConnector{apiBase: server.URL}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), model.Bookmark{
		MangaID: "https://mangadex.org/title/22440/manga-alpha",
		Title:   "Manga Alpha",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != "chapter-1" {
		t.Fatalf("chapters = %+v", chapters)
	}
}

func TestMangaDexHTMLAPIResponseIsReportedAsChallenge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><html><body>edge challenge</body></html>"))
	}))
	defer server.Close()

	var result map[string]any
	err := fetchMangaDexJSON(context.Background(), server.Client(), server.URL, "https://mangadex.org", &result)
	if err == nil || !strings.Contains(err.Error(), "edge challenge") {
		t.Fatalf("HTML response error = %v, want edge challenge diagnosis", err)
	}
	if got := connectorErrorCategory(err); got != "HTML challenge or block page" {
		t.Fatalf("error category = %q", got)
	}
}
