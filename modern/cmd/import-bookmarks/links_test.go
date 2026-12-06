package main

import (
	"testing"
)

func TestPlanBookmarkLinksExtractsAndGroupsMangaURLs(t *testing.T) {
	input := []byte(`<div>
<a href="https://mangadex.org/title/257176a4-3893-4db5-94da-6d34e3f22d84/example">Meikyuu Metro</a>
<a href="https://mangadex.org/title/257176a4-3893-4db5-94da-6d34e3f22d84/example#characters">duplicate title</a>
<a href="https://mangadex.org/chapter/257176a4-3893-4db5-94da-6d34e3f22d84">chapter</a>
<a href="https://xbato.com/title/148096-the-water-magician-official/3160007-vol_2_ch_8">xBato chapter</a>
<a href="https://manganelo.com/manga/example">unsupported title</a>
<a href="https://mangaplus.shueisha.co.jp/viewer/1016128">Manga Plus chapter</a>
<a href="https://asuracomic.net/">source homepage</a>
<a href="https://youtu.be/VXJaaENyjS8?si=one&amp;t=20">video</a>
<a href="https://open.spotify.com/episode/1234567890">podcast episode</a>
https://www.mangahere.cc/manga/example/
</div>`)

	plan, err := planBookmarkLinks("links.html", input)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Stats.UniqueURLs != 9 {
		t.Fatalf("unique URLs = %d, want 9", plan.Stats.UniqueURLs)
	}
	if plan.Stats.SupportedTitles != 2 {
		t.Fatalf("supported titles = %d, want 2", plan.Stats.SupportedTitles)
	}
	if plan.Stats.ChapterLinks != 3 {
		t.Fatalf("chapter links = %d, want 3", plan.Stats.ChapterLinks)
	}
	if plan.Stats.UnsupportedManga != 1 {
		t.Fatalf("unsupported manga links = %d, want 1", plan.Stats.UnsupportedManga)
	}
	if plan.Stats.OtherLinks != 3 {
		t.Fatalf("other links = %d, want 3", plan.Stats.OtherLinks)
	}
	if got := plan.SupportedTitles[0].Host; got != "mangadex.org" {
		t.Fatalf("first supported host = %q, want mangadex.org", got)
	}
	if got := plan.SupportedTitles[1].Connector; got != "mangahere" {
		t.Fatalf("second supported connector = %q, want mangahere", got)
	}
	if got := plan.UnsupportedManga[0].Host; got != "manganelo.com" {
		t.Fatalf("unsupported manga host = %q, want manganelo.com", got)
	}
	if got := plan.ChapterLinks[2].Host; got != "xbato.com" {
		t.Fatalf("third chapter host = %q, want xbato.com", got)
	}
	for i := 1; i < len(plan.ByHost); i++ {
		if plan.ByHost[i-1].Host > plan.ByHost[i].Host {
			t.Fatalf("host report is not sorted: %q before %q", plan.ByHost[i-1].Host, plan.ByHost[i].Host)
		}
	}
}

func TestNormalizeLinkDropsTrackingFragmentAndTrailingPunctuation(t *testing.T) {
	got, err := normalizeLink(" https://example.org/manga?id=4&amp;ref=feed#top). ")
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://example.org/manga?id=4&ref=feed"; got != want {
		t.Fatalf("normalized URL = %q, want %q", got, want)
	}
}
