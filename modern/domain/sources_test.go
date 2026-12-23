package domain

import (
	"strings"
	"testing"
)

func TestAvailableSourcesDescribeRegisteredConnectors(t *testing.T) {
	sources := AvailableSources()
	if len(sources) != len(NewConnectors()) || len(sources) == 0 {
		t.Fatalf("sources = %d; registered connectors = %d", len(sources), len(NewConnectors()))
	}
	for index, source := range sources {
		if source.ID == "" || source.Name == "" || source.URL == "" {
			t.Fatalf("source %d is missing an ID, name, or URL: %+v", index, source)
		}
		if index > 0 && sources[index-1].ID >= source.ID {
			t.Fatalf("sources are not sorted by ID: %q before %q", sources[index-1].ID, source.ID)
		}
	}
	for id, wantURL := range map[string]string{
		"mangadex":        "https://mangadex.org",
		"mangadot":        "https://mangadot.net",
		"mangauno":        "https://manga.uno",
		"zazamanga":       "https://www.zazamanga.com",
		"mangakatana":     "https://mangakatana.com",
		"asurascans":      "https://asurascans.com",
		"komascans":       "https://komascans.com",
		"nhentai":         "https://nhentai.net",
		"comick":          "https://comick.dev",
		"webtoon":         "https://www.webtoons.com",
		"xoxocomic":       "https://xoxocomic.com",
		"ocecomic":        "https://ocecomic.com",
		"xcomicme":        "https://xcomic.me",
		"mangakakalotfun": "https://mangahub.io",
		"komikindo":       "https://komikindo.ch",
		"nexustoon":       "https://nexustoon.com",
		"roliascan":       "https://roliascan.com",
		"yskcomics":       "https://www.ysk-comics.com",
		"comizy":          "https://comizy.io",
	} {
		var found bool
		for _, source := range sources {
			if source.ID == id {
				found = true
				if source.URL != wantURL {
					t.Errorf("%s URL = %q, want %q", id, source.URL, wantURL)
				}
				if len(source.Tags) == 0 {
					t.Errorf("%s has no source tags", id)
				}
			}
		}
		if !found {
			t.Errorf("source %q was not returned", id)
		}
	}
	for _, source := range sources {
		if source.ID == "comizy" && source.Language != "en" {
			t.Errorf("comizy language = %q; want en", source.Language)
		}
	}
}

func TestBookmarkFromSupportedMangaURLs(t *testing.T) {
	cases := []struct {
		url       string
		connector string
		title     string
		mangaID   string
	}{
		{"https://asuracomic.net/series/space-cheon-ma-3077", "asurascans", "space cheon ma 3077", ""},
		{"https://asurascans.com/comics/the-ultimate-shut-in-ce13e3a9", "asurascans", "the ultimate shut in", ""},
		{"https://asurascans.com/comics/murim-login-ce13e3a9", "asurascans", "murim login", ""},
		{"https://isekaiscan.com/manga/damn-reincarnation/", "isekaiscan", "damn reincarnation", "https://isekaiscan.to/manga/damn-reincarnation/"},
		{"https://manganelo.com/manga/isekai_ojisan", "manganel", "isekai ojisan", "https://www.manganato.gg/manga/isekai_ojisan"},
		{"https://mangakakalots.com/manga/solo-leveling", "mangakakalot", "solo leveling", "https://www.mangakakalot.gg/manga/solo-leveling"},
		{"https://readmanganato.com/manga/example", "manganel", "example", "https://www.manganato.gg/manga/example"},
		{"https://komascans.com/en/series/worn-and-torn-newbie", "komascans", "worn and torn newbie", ""},
		{"https://nhentai.net/g/529925/", "nhentai", "nHentai gallery 529925", ""},
		{"https://comick.dev/comic/underground-colosseum-sen", "comick", "underground colosseum sen", "underground-colosseum-sen"},
		{"https://comick.io/comic/underground-colosseum-sen", "comick", "underground colosseum sen", "underground-colosseum-sen"},
		{"https://comick.dev/comic/one-piece?hid=stable-1", "comick", "one piece", "stable-1"},
		{"https://mangadot.net/manga/22331", "mangadot", "22331", ""},
		{"https://mangadot.to/manga/22331", "mangadot", "22331", "https://mangadot.net/manga/22331"},
		{"https://manga.uno/m/loner-life-in-another-world", "mangauno", "loner life in another world", ""},
		{"https://www.zazamanga.com/manga/loner-life-in-another-world", "zazamanga", "loner life in another world", ""},
		{"https://www.mangahere.cc/manga/example_title/", "mangahere", "example title", "/manga/example_title/"},
		{"https://mangadex.org/title/961358c8-fc5b-45ce-b1ff-d349affae601/eleceed", "mangadex", "eleceed", "https://mangadex.org/title/961358c8-fc5b-45ce-b1ff-d349affae601"},
		{"https://mangahub.io/manga/a-title", "mangakakalotfun", "a title", ""},
		{"https://mangakatana.one/manga/infinite-leveling-murim", "mangakatana", "infinite leveling murim", ""},
		{"https://mangakatana.live/manga/infinite-leveling-murim", "mangakatana", "infinite leveling murim", ""},
		{"https://mangakatana.com/manga/infinite-leveling-murim", "mangakatana", "infinite leveling murim", ""},
		{"https://komikindo.ch/komik/tada-de-wa-dakaremasen/", "komikindo", "tada de wa dakaremasen", ""},
		{"https://usw-m.webtoons.com/en/thriller/pigpen/list?title_no=2275", "webtoon", "pigpen", "https://www.webtoons.com/en/thriller/pigpen/list?title_no=2275"},
		{"https://xoxocomic.com/comic/a-game-of-thrones", "xoxocomic", "a game of thrones", ""},
		{"https://ocecomic.com/comic/154856/a-game-of-thrones", "ocecomic", "a game of thrones", ""},
		{"https://xcomic.me/source/2vawxm", "xcomicme", "2vawxm", ""},
		{"https://nexustoon.com/comic/elf-who-likes-to-be-humiliated/", "nexustoon", "elf who likes to be humiliated", ""},
		{"https://comizy.io/betrayed-by-the-hero-i-formed-a-milf-party-with-his-mom/chapter-15-5?ref=reader", "comizy", "betrayed by the hero i formed a milf party with his mom", "https://comizy.io/betrayed-by-the-hero-i-formed-a-milf-party-with-his-mom"},
		{"https://www.comizy.io/betrayed-by-the-hero-i-formed-a-milf-party-with-his-mom", "comizy", "betrayed by the hero i formed a milf party with his mom", "https://comizy.io/betrayed-by-the-hero-i-formed-a-milf-party-with-his-mom"},
		{"https://comizy.io/betrayed-by-the-hero-i-formed-a-milf-party-with-his-mom/extra-20-5", "comizy", "betrayed by the hero i formed a milf party with his mom", "https://comizy.io/betrayed-by-the-hero-i-formed-a-milf-party-with-his-mom"},
		{"https://www.ysk-comics.com/en/comic/Animosity-2016", "yskcomics", "Animosity (2016)", ""},
		{"https://ysk-comics.com/en/comic/Animosity-2016?utm_source=search", "yskcomics", "Animosity (2016)", "https://www.ysk-comics.com/en/comic/Animosity-2016"},
	}
	for _, test := range cases {
		t.Run(test.connector, func(t *testing.T) {
			bookmark, err := BookmarkFromURL(test.url)
			if err != nil {
				t.Fatal(err)
			}
			wantMangaID := test.mangaID
			if wantMangaID == "" {
				wantMangaID = test.url
			}
			if bookmark.Connector != test.connector || !strings.EqualFold(bookmark.Title, test.title) || bookmark.MangaID != wantMangaID {
				t.Fatalf("bookmark = %+v; want connector=%q title=%q url=%q", bookmark, test.connector, test.title, wantMangaID)
			}
		})
	}
}

func TestBookmarkFromMangaDexURLsUseStableUUIDIdentity(t *testing.T) {
	const wantID = "https://mangadex.org/title/a8ded87c-349d-413a-b412-e6f379c7ed36"
	for _, input := range []string{
		wantID,
		wantID + "/blunt-type-ogre-girl-s-way-to-live-streaming",
		"https://www.mangadex.org/title/A8DED87C-349D-413A-B412-E6F379C7ED36/anything?tab=chapters#top",
	} {
		bookmark, err := BookmarkFromURL(input)
		if err != nil {
			t.Fatalf("BookmarkFromURL(%q): %v", input, err)
		}
		if bookmark.Connector != "mangadex" || bookmark.MangaID != wantID {
			t.Errorf("BookmarkFromURL(%q) = connector=%q mangaID=%q; want canonical MangaDex ID %q", input, bookmark.Connector, bookmark.MangaID, wantID)
		}
	}
}

func TestCanonicalMangaDexMangaIDNormalizesRawAndURLForms(t *testing.T) {
	const want = "a8ded87c-349d-413a-b412-e6f379c7ed36"
	for _, input := range []string{
		want,
		"A8DED87C-349D-413A-B412-E6F379C7ED36",
		"https://mangadex.org/title/A8DED87C-349D-413A-B412-E6F379C7ED36/anything?tab=chapters#top",
	} {
		if got := CanonicalMangaDexMangaID(input); got != want {
			t.Errorf("CanonicalMangaDexMangaID(%q) = %q; want %q", input, got, want)
		}
	}
	if got := CanonicalMangaDexMangaID("legacy-22440"); got != "" {
		t.Errorf("CanonicalMangaDexMangaID(legacy ID) = %q; want empty", got)
	}
}

func TestBookmarkFromMangaHereURLsUseCanonicalPathID(t *testing.T) {
	const wantID = "/manga/ikitemasu_ka_honda_kun/"
	for _, input := range []string{
		"https://www.mangahere.cc/manga/ikitemasu_ka_honda_kun/",
		"https://mangahere.cc/manga/ikitemasu_ka_honda_kun/?utm_source=catalog",
		"http://www.mangahere.cc/manga/ikitemasu_ka_honda_kun/",
	} {
		bookmark, err := BookmarkFromURL(input)
		if err != nil {
			t.Fatalf("BookmarkFromURL(%q): %v", input, err)
		}
		if bookmark.Connector != "mangahere" || bookmark.MangaID != wantID {
			t.Errorf("BookmarkFromURL(%q) = %+v; want MangaHere ID %q", input, bookmark, wantID)
		}
	}
}

func TestBookmarkFromURLRejectsUnsupportedAndUnsafeInputs(t *testing.T) {
	for _, input := range []string{
		"https://example.invalid/manga/title",
		"https://asuracomic.net/",
		"https://comick.dev/search?q=sample",
		"javascript:alert(1)",
		"https://user@asuracomic.net/series/title",
		"not a URL",
	} {
		if bookmark, err := BookmarkFromURL(input); err == nil {
			t.Errorf("BookmarkFromURL(%q) = %+v, want error", input, bookmark)
		}
	}
}
