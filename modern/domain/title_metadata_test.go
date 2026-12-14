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

func TestMangaMetadataFromHTMLIgnoresGlobalGenreNavigation(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<html><body>
		<nav><ul class="sub-menu genres">
			<li class="menu-item"><a href="/genres/action/">Action</a></li>
			<li class="menu-item"><a href="/genres/adventure/">Adventure</a></li>
			<li class="menu-item"><a href="/genres/comedy/">Comedy</a></li>
			<li class="menu-item"><a href="/genres/cooking/">Cooking</a></li>
			<li class="menu-item"><a href="/genres/doujinshi/">Doujinshi</a></li>
			<li class="menu-item"><a href="/genres/manhwa/">Manhwa</a></li>
		</ul></nav>
		<main><h1>Arcane Sniper</h1><div class="genres-content">
			<a href="/genres/action/">Action</a>
			<a href="/genres/fantasy/">Fantasy</a>
			<a href="/genres/shounen/">Shounen</a>
		</div></main>
	</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	title, tags := mangaMetadataFromHTML(doc, "fallback title")
	if title != "Arcane Sniper" {
		t.Fatalf("title = %q", title)
	}
	if !reflect.DeepEqual(tags, []string{"Action", "Fantasy", "Shounen"}) {
		t.Fatalf("tags = %v; want only title-specific genres", tags)
	}
}

func TestMangaMetadataFromHTMLUsesContentTaxonomyWhenNoGenreBlockExists(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<html><body>
		<nav><a href="/genres/action/">Action</a><a href="/genres/comedy/">Comedy</a></nav>
		<main><h1>Story</h1><article><a href="/genre/scifi">Sci-Fi</a></article></main>
	</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	_, tags := mangaMetadataFromHTML(doc, "fallback title")
	if !reflect.DeepEqual(tags, []string{"Sci-Fi"}) {
		t.Fatalf("tags = %v; want only content taxonomy", tags)
	}
}
