package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaFireAdapterListsEnglishAndIndonesianChaptersAndImageTiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha.x123":
			_, _ = fmt.Fprint(w, `<section class="m-list"><div class="dropdown-menu"><a data-code="en">English</a><a data-code="id">Indonesian</a><a data-code="ja">Japanese</a></div></section>`)
		case "/ajax/read/x123/chapter/en":
			_, _ = fmt.Fprint(w, `{"result":{"html":"<a data-id=\"101\" href=\"/chapter-1\">Chapter 1</a>"}}`)
		case "/ajax/read/x123/chapter/id":
			_, _ = fmt.Fprint(w, `{"result":{"html":"<a data-id=\"201\" href=\"/chapter-1-id\">Chapter 1</a>"}}`)
		case "/ajax/read/x123/volume/en", "/ajax/read/x123/volume/id":
			_, _ = fmt.Fprint(w, `{"result":{"html":""}}`)
		case "/ajax/read/chapter/101":
			_, _ = fmt.Fprint(w, `{"result":{"images":[["/images/1.jpg",null,0],["/images/2.jpg",null,1]]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := mangaFireConnector{base: server.URL}
	bookmark := model.Bookmark{Connector: "mangafire", MangaID: "/manga/alpha.x123", Title: "Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 {
		t.Fatalf("chapters = %+v", chapters)
	}
	if chapters[0].Language != "en" || chapters[1].Language != "id" {
		t.Fatalf("chapter languages = %+v", chapters)
	}
	var item struct {
		ItemID string `json:"itemid"`
	}
	if err := json.Unmarshal([]byte(chapters[0].ID), &item); err != nil || item.ItemID != "101" {
		t.Fatalf("English chapter ID = %q, err = %v", chapters[0].ID, err)
	}

	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != server.URL+"/images/1.jpg" || pages[0].Scramble != 0 || pages[1].Scramble != 1 {
		t.Fatalf("pages = %+v", pages)
	}
	if got := mangaFireImageName(1, pages[1], "image/jpeg"); got != "0002.png" {
		t.Fatalf("scrambled page filename = %q", got)
	}
}

func TestMangaFireAdapterAcceptsCurrentIDSlugURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/7nk1-the-apothecary-diaries-maomaos-notes-from-the-inner-palace", "/title/7nk1-the-apothecary-diaries-maomaos-notes-from-the-inner-palace":
			_, _ = fmt.Fprint(w, `<section class="m-list"><div class="dropdown-menu"><a data-code="en">English</a></div></section>`)
		case "/ajax/read/7nk1/chapter/en":
			_, _ = fmt.Fprint(w, `{"result":{"html":"<a data-id=\"701\" href=\"/chapter-70-5\">Vol.17 Ch.70.5</a>"}}`)
		case "/ajax/read/7nk1/volume/en":
			_, _ = fmt.Fprint(w, `{"result":{"html":""}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := mangaFireConnector{base: server.URL}
	for _, route := range []string{
		"/manga/7nk1-the-apothecary-diaries-maomaos-notes-from-the-inner-palace",
		"/title/7nk1-the-apothecary-diaries-maomaos-notes-from-the-inner-palace",
	} {
		t.Run(route, func(t *testing.T) {
			bookmark := model.Bookmark{
				Connector: "mangafire",
				MangaID:   route,
				Title:     "The Apothecary Diaries: Maomao's Notes from the Inner Palace",
			}
			chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
			if err != nil {
				t.Fatal(err)
			}
			if len(chapters) != 1 || chapters[0].Title != "Vol.17 Ch.70.5" || chapters[0].Language != "en" {
				t.Fatalf("chapters = %+v, want the English Chapter 70.5 listing", chapters)
			}
		})
	}
}

func TestReverseMangaFireImageRestoresTiles(t *testing.T) {
	original := image.NewRGBA(image.Rect(0, 0, 5, 1))
	for x := 0; x < 5; x++ {
		original.SetRGBA(x, 0, color.RGBA{R: uint8(20 + x*20), G: uint8(x * 7), A: 255})
	}

	scrambled := image.NewRGBA(original.Bounds())
	lastColumn := 4
	for destination := 0; destination < 5; destination++ {
		source := destination
		if destination < lastColumn {
			source = (lastColumn - destination + 1) % lastColumn
		}
		scrambled.Set(source, 0, original.At(destination, 0))
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, scrambled); err != nil {
		t.Fatal(err)
	}

	decoded, err := reverseMangaFireImage(encoded.Bytes(), 1)
	if err != nil {
		t.Fatal(err)
	}
	result, _, err := image.Decode(bytes.NewReader(decoded))
	if err != nil {
		t.Fatal(err)
	}
	for x := 0; x < 5; x++ {
		want := color.RGBAModel.Convert(original.At(x, 0)).(color.RGBA)
		got := color.RGBAModel.Convert(result.At(x, 0)).(color.RGBA)
		if got != want {
			t.Errorf("pixel %d = %#v; want %#v", x, got, want)
		}
	}
}
