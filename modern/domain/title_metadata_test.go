package domain

import (
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestMangaMetadataFromHTMLUsesTitleAndTaxonomyLinks(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<html><head><meta property="og:title" content="Wrong | R34Porn"></head><body><main><h1>Azula's Secret Pre-Fight Ritual</h1><div class="genres-content"><a href="/genre/adult">Adult</a><a href="/genre/fan-comic">Fan Comic</a><a href="/genre/adult"> Adult </a></div><div class="reading-content"><a href="/chapter/1">Chapter 1</a></div></main></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	title, tags := mangaMetadataFromHTML(doc, "fallback title")
	if title != "Azula's Secret Pre-Fight Ritual" {
		t.Fatalf("title = %q", title)
	}
	if !reflect.DeepEqual(tags, []string{"Adult", "Fan Comic"}) {
		t.Fatalf("tags = %v", tags)
	}
}
