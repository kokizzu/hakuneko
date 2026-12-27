package domain

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type Chapter struct {
	ID         string   `json:"-"`
	Title      string   `json:"-"`
	Number     string   `json:"-"`
	Language   string   `json:"-"`
	MangaTitle string   `json:"-"`
	MangaTags  []string `json:"-"`
}

type Page struct {
	URL      string
	Referer  string
	Scramble int
}

type Connector interface {
	ID() string
	ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error)
	ListPages(context.Context, *http.Client, Chapter) ([]Page, error)
}

type siteConnector struct {
	id                       string
	base                     string
	kind                     string
	defaultLanguage          string
	chapterAugmentConnectors map[string]Connector
	chapterAugmentRoutes     map[string]chapterAugmentRoute
}

func (c siteConnector) ID() string { return c.id }

func NewConnectors() map[string]Connector {
	mangaUno := mangaUnoConnector{base: "https://manga.uno"}
	connectors := map[string]Connector{
		"mangadex":        mangaDexConnector{},
		"mangafire":       mangaFireConnector{base: "https://mangafire.to"},
		"mangadot":        siteConnector{id: "mangadot", base: "https://mangadot.net", kind: "mangadot", defaultLanguage: "en"},
		"mangauno":        mangaUno,
		"zazamanga":       siteConnector{id: "zazamanga", base: "https://www.zazamanga.com", kind: "wordpress", defaultLanguage: "en"},
		"webtoon":         siteConnector{id: "webtoon", base: "https://www.webtoons.com", kind: "webtoon", defaultLanguage: "en"},
		"xoxocomic":       siteConnector{id: "xoxocomic", base: "https://xoxocomic.com", kind: "xoxocomic", defaultLanguage: "en"},
		"ocecomic":        siteConnector{id: "ocecomic", base: "https://ocecomic.com", kind: "ocecomic", defaultLanguage: "en"},
		"batoto":          batotoConnector{base: "https://bato.to"},
		"hentai2read":     hentai2ReadConnector{base: "https://hentai2read.com"},
		"mangakakalotfun": mangaHubConnector{base: "https://mangahub.io", apiURL: "https://api.mghcdn.com/graphql", cdnBase: "https://imgx.mghcdn.com", path: "m01", access: &mangaHubAccessState{}},
		"mangant":         siteConnector{id: "mangant", base: "https://mangant.com", kind: "wordpress", defaultLanguage: "en"},
		"tsumino":         tsuminoConnector{base: "https://www.tsumino.com"},
		"mangahere": siteConnector{
			id: "mangahere", base: "https://www.mangahere.cc", kind: "mangahere", defaultLanguage: "en",
			chapterAugmentConnectors: map[string]Connector{"mangauno": mangaUno},
			chapterAugmentRoutes: map[string]chapterAugmentRoute{
				"/manga/hitoribocchi_no_isekai_kouryaku/": {
					connectorID: "mangauno",
					mangaID:     "https://manga.uno/m/loner-life-in-another-world",
					chapterNumbers: map[string]struct{}{
						"26.1": {},
						"26.2": {},
					},
				},
			},
		},
		"mangahasu":            siteConnector{id: "mangahasu", base: "https://mangahasu.me", kind: "mangahasu", defaultLanguage: "en"},
		"manganel":             siteConnector{id: "manganel", base: "https://www.manganato.gg", kind: "manganel", defaultLanguage: "en"},
		"mangabat":             siteConnector{id: "mangabat", base: "https://www.mangabats.com", kind: "mangabat", defaultLanguage: "en"},
		"mangapill":            siteConnector{id: "mangapill", base: "https://mangapill.com", kind: "mangapill", defaultLanguage: "en"},
		"mangakakalot":         siteConnector{id: "mangakakalot", base: "https://www.mangakakalot.gg", kind: "manganel", defaultLanguage: "en"},
		"komascans":            siteConnector{id: "komascans", base: "https://komascans.com", kind: "komascans", defaultLanguage: "en"},
		"isekaiscan":           siteConnector{id: "isekaiscan", base: "https://isekaiscan.to", kind: "wordpress", defaultLanguage: "en"},
		"manhwasmut":           siteConnector{id: "manhwasmut", base: "https://manhwasmut.com", kind: "flatmanga", defaultLanguage: "en"},
		"manhuaus":             siteConnector{id: "manhuaus", base: "https://manhuaus.com", kind: "wordpress", defaultLanguage: "en"},
		"mangaread":            siteConnector{id: "mangaread", base: "https://www.mangaread.org", kind: "wordpress", defaultLanguage: "en"},
		"kissmangain":          siteConnector{id: "kissmangain", base: "https://kissmanga.in", kind: "wordpress", defaultLanguage: "en"},
		"hiperdex":             siteConnector{id: "hiperdex", base: "https://hiperdex.com", kind: "wordpress", defaultLanguage: "en"},
		"komiku":               siteConnector{id: "komiku", base: "https://komiku.id", kind: "komiku", defaultLanguage: "id"},
		"mangatown":            siteConnector{id: "mangatown", base: "https://www.mangatown.com", kind: "mangatown", defaultLanguage: "en"},
		"asurascans":           siteConnector{id: "asurascans", base: "https://asurascans.com", kind: "asura", defaultLanguage: "en"},
		"xcomic":               siteConnector{id: "xcomic", base: "https://xcomic.net", kind: "xcomic", defaultLanguage: "en"},
		"xcomicme":             siteConnector{id: "xcomicme", base: "https://xcomic.me", kind: "xcomic", defaultLanguage: "en"},
		"lonerlife":            siteConnector{id: "lonerlife", base: "https://lonerlifeinanotherworld.website", kind: "comic-easel", defaultLanguage: "en"},
		"nhentai":              &nhentaiConnector{base: "https://nhentai.net", minInterval: 3200 * time.Millisecond},
		"1stkissmanhua":        siteConnector{id: "1stkissmanhua", base: "https://1stkissmanhua.com", kind: "wordpress", defaultLanguage: "en"},
		"365manga":             siteConnector{id: "365manga", base: "https://365manga.com", kind: "wordpress", defaultLanguage: "en"},
		"allporncomic":         siteConnector{id: "allporncomic", base: "https://allporncomic.com", kind: "wordpress", defaultLanguage: "en"},
		"r34porn":              siteConnector{id: "r34porn", base: "https://r34porn.net", kind: "wordpress", defaultLanguage: "en"},
		"comicsvalley":         siteConnector{id: "comicsvalley", base: "https://comicsvalley.com", kind: "wordpress", defaultLanguage: "en"},
		"getmanhwa":            siteConnector{id: "getmanhwa", base: "https://getmanhwa.co", kind: "wordpress", defaultLanguage: "en"},
		"instamanhwa":          siteConnector{id: "instamanhwa", base: "https://www.instamanhwa.com", kind: "wordpress", defaultLanguage: "en"},
		"manhwatop":            siteConnector{id: "manhwatop", base: "https://manhwatop.com", kind: "wordpress", defaultLanguage: "en"},
		"platinumscans":        siteConnector{id: "platinumscans", base: "https://platinumscans.com", kind: "wordpress", defaultLanguage: "en"},
		"mangazuki":            siteConnector{id: "mangazuki", base: "https://mangazuki.me", kind: "wordpress", defaultLanguage: "en"},
		"manhuafast":           siteConnector{id: "manhuafast", base: "https://manhuafast.com", kind: "wordpress", defaultLanguage: "en"},
		"komikcast":            siteConnector{id: "komikcast", base: komikcastCurrentBase, kind: "mangastream", defaultLanguage: "id"},
		"komikucom":            siteConnector{id: "komikucom", base: "https://komiku.com", kind: "mangastream", defaultLanguage: "id"},
		"readkomik":            siteConnector{id: "readkomik", base: "https://www.readkomik.com", kind: "mangastream", defaultLanguage: "en"},
		"cosmicscansid":        siteConnector{id: "cosmicscansid", base: "https://cosmicscans.id", kind: "mangastream", defaultLanguage: "id"},
		"komikindo":            siteConnector{id: "komikindo", base: "https://komikindo.ch", kind: "mangastream", defaultLanguage: "id"},
		"komikindoid":          siteConnector{id: "komikindoid", base: "https://komikindo.id", kind: "mangastream", defaultLanguage: "id"},
		"aquamanga":            siteConnector{id: "aquamanga", base: "https://aquamanga.com", kind: "wordpress", defaultLanguage: "en"},
		"mangabuddy":           siteConnector{id: "mangabuddy", base: "https://mangabuddy.com", kind: "mangabuddy", defaultLanguage: "en"},
		"mangak":               siteConnector{id: "mangak", base: "https://mangak.io", kind: "mangak", defaultLanguage: "en"},
		"holymanga":            siteConnector{id: "holymanga", base: "https://w30.holymanga.net", kind: "holymanga", defaultLanguage: "en"},
		"mangafreak":           siteConnector{id: "mangafreak", base: "https://mangafreak.me", kind: "mangafreak", defaultLanguage: "en"},
		"mangajar":             siteConnector{id: "mangajar", base: "https://mangajar.com", kind: "mangajar", defaultLanguage: "en"},
		"mangakatana":          siteConnector{id: "mangakatana", base: "https://mangakatana.com", kind: "mangakatana", defaultLanguage: "en"},
		"kisscomic":            siteConnector{id: "kisscomic", base: "https://readcomiconline.li", kind: "kisscomic", defaultLanguage: "en"},
		"comicextra":           siteConnector{id: "comicextra", base: "https://comixextra.com", kind: "comicextra", defaultLanguage: "en"},
		"readcomicsonline":     siteConnector{id: "readcomicsonline", base: "https://readcomicsonline.ru", kind: "mangareader", defaultLanguage: "en"},
		"readcomicbooksonline": siteConnector{id: "readcomicbooksonline", base: "https://comicpunch.net", kind: "readcomicbooksonline", defaultLanguage: "en"},
		"manganelotoday":       siteConnector{id: "manganelotoday", base: "http://manganelo.today", kind: "anyacg", defaultLanguage: "en"},
		"mangastreamtoday":     siteConnector{id: "mangastreamtoday", base: "http://readms.today", kind: "anyacg", defaultLanguage: "en"},
		"mangaraw":             siteConnector{id: "mangaraw", base: "https://www.mgeko.cc", kind: "mangaraw"},
		"nexustoon":            siteConnector{id: "nexustoon", base: "https://nexustoon.com", kind: "nexustoon", defaultLanguage: "en"},
		"roliascan":            siteConnector{id: "roliascan", base: "https://roliascan.com", kind: "roliascan", defaultLanguage: "en"},
		"comick":               comicKConnector{apiURL: "https://api.comick.dev", catalogAPIURL: "https://api.comick.dev", imageBase: "https://meo.comick.pictures"},
		"comizy":               comizyConnector{base: "https://comizy.io"},
		"arcticcoldwar":        arcticColdWarConnector{base: "https://arcticcoldwar.com"},
		"dynasty":              siteConnector{id: "dynasty", base: "https://dynasty-scans.com", kind: "dynasty", defaultLanguage: "en"},
		"yskcomics":            yskComicsConnector{siteBase: "https://www.ysk-comics.com", apiBase: "https://api.ysk-comics.com/api/v1", cdnHost: "cdn.ysk-comics.com"},
	}
	connectors["batoto"] = newSourceFallbackConnectorWithRoutes("batoto", connectors["batoto"], map[string]Connector{
		"mangadex":  connectors["mangadex"],
		"komikindo": connectors["komikindo"],
	}, map[string]sourceFallbackRoute{
		"/series/97336/bondage-play":            {connectorID: "mangadex", mangaID: "4dd06513-2bbb-4e0c-8313-d9e619afdfd2"},
		"/series/33411/love-junkies":            {connectorID: "mangadex", mangaID: "15e5a10e-f9f6-4e0f-b0fb-b14171b9054d"},
		"/series/26511/the-ruler-of-the-land":   {connectorID: "mangadex", mangaID: "8d522601-dd9c-4f12-8cee-b918c8ae0539"},
		"/series/109915/tada-de-wa-dakaremasen": {connectorID: "komikindo", mangaID: "/komik/tada-de-wa-dakaremasen/"},
	})
	connectors["mangakakalotfun"] = newSourceFallbackConnector("mangakakalotfun", connectors["mangakakalotfun"], connectors["mangadex"], map[string]string{
		"astro-king-summoned-as-a-hero-i-turned-out-to-be-low-rank-so-i-made-a-maid-harem": "e5b86815-b2f6-4f3e-a5ac-374a9423235f",
	})
	connectors["mangant"] = newSourceFallbackConnector("mangant", connectors["mangant"], connectors["mangadex"], map[string]string{
		"/manga/boys-abyss-32356": "5439fe65-5b3a-420e-9ef4-27c9bcc49c5a",
	})
	return connectors
}

func (c siteConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	if c.id == "komikcast" && isKomikCastV2MangaID(bookmark.MangaID) {
		return komikcastV2Chapters(ctx, client, c.base, bookmark)
	}
	switch c.kind {
	case "mangakatana":
		return mangaKatanaChapters(ctx, client, c.base, bookmark)
	case "holymanga":
		return holyMangaChapters(ctx, client, c.base, bookmark)
	case "mangajar":
		return mangaJarChapters(ctx, client, c.base, bookmark)
	case "mangabuddy":
		return mangaBuddyChapters(ctx, client, c.base, bookmark)
	case "mangak":
		return mangakChapters(ctx, client, c.base, bookmark)
	case "mangaraw":
		return mangaRawChapters(ctx, client, c.base, bookmark)
	case "asura":
		return asuraChapters(ctx, client, c.base, bookmark)
	case "xcomic":
		return xcomicChapters(ctx, client, c.base, bookmark)
	case "mangabat":
		return mangaBatChapters(ctx, client, c.base, bookmark)
	case "nexustoon":
		return nexusToonChapters(ctx, client, c.base, bookmark)
	case "mangahere":
		chapters, err := mangaHereChapters(ctx, client, c.base, bookmark)
		if err != nil {
			return nil, err
		}
		if len(c.chapterAugmentRoutes) > 0 {
			chapters, err = augmentChapterList(ctx, client, bookmark, chapters, c.chapterAugmentConnectors, c.chapterAugmentRoutes)
			if err != nil {
				return nil, err
			}
		}
		return uniqueChapters(chapters), nil
	case "komascans":
		return komaScansChapters(ctx, client, c.base, bookmark)
	case "xoxocomic":
		return xoxocomicChapters(ctx, client, c.base, bookmark)
	case "ocecomic":
		return ocecomicChapters(ctx, client, c.base, bookmark)
	case "roliascan":
		return roliaScanChapters(ctx, client, c.base, bookmark)
	case "mangadot":
		return mangaDotChapters(ctx, client, c.base, bookmark)
	case "comic-easel":
		return comicEaselChapters(ctx, client, c.base, bookmark)
	case "dynasty":
		return dynastyChapters(ctx, client, c.base, bookmark)
	}
	uri, err := siteURL(c.base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	referer := c.base
	if c.id == "komikcast" {
		referer = komikcastLegacyBase
	}
	doc, err := fetchHTML(ctx, client, uri, referer)
	if err != nil {
		return nil, err
	}
	if c.kind == "comicextra" && isJavaScriptRedirectInterstitial(doc) {
		return nil, errors.New("ComicExtra returned a JavaScript redirect interstitial instead of a series page")
	}
	chapterDocs := []*html.Node{doc}
	if c.kind == "webtoon" {
		chapterDocs, err = webtoonChapterListDocs(ctx, client, uri, referer, doc)
		if err != nil {
			return nil, err
		}
	}
	var result []Chapter
	for _, chapterDoc := range chapterDocs {
		walk(chapterDoc, func(node *html.Node) {
			if node.Type != html.ElementNode || node.DataAtom != atom.A {
				return
			}
			var parentMatch bool
			switch c.kind {
			case "mangahere":
				parentMatch = hasAncestorID(node, "chapterlist")
			case "mangapill":
				href, parseErr := url.Parse(attribute(node, "href"))
				parentMatch = parseErr == nil && strings.HasPrefix(href.Path, "/chapters/")
			case "mangahasu":
				parentMatch = hasAncestorClass(node, "list-chapter")
			case "manganel":
				parentMatch = hasAncestorClass(node, "chapter-list")
			case "komiku":
				parentMatch = hasAncestorID(node, "Daftar_Chapter")
			case "mangatown":
				parentMatch = hasAncestorClass(node, "chapter_list")
			case "wordpress":
				parentMatch = hasClass(node, "wp-manga-chapter") || hasAncestorClass(node, "wp-manga-chapter")
			case "flatmanga":
				parentMatch = hasClass(node, "chapter") && hasAncestorID(node, "tab-chapper")
			case "mangastream":
				parentMatch = hasAncestorID(node, "chapterlist") || hasAncestorID(node, "chapter_list") || hasAncestorClass(node, "komik_info-chapters")
			case "mangakatana":
				parentMatch = hasAncestorClass(node, "chapters")
			case "mangafreak":
				parentMatch = hasAncestorClass(node, "manga_series_list")
			case "mangareader":
				parentMatch = hasAncestorClass(node, "chapters")
			case "comicextra":
				parentMatch = hasAncestorID(node, "list")
			case "kisscomic":
				parentMatch = hasAncestorClass(node, "episodeList") || (hasAncestorClass(node, "section") && hasAncestorClass(node, "list"))
			case "readcomicbooksonline":
				parentMatch = hasAncestorClass(node, "field-item") && hasAncestorClass(node, "chapter")
			case "anyacg":
				parentMatch = hasAncestorClass(node, "cl")
			case "webtoon":
				parentMatch = hasClass(node, "detail_list_link") && hasAncestorClass(node, "_episodeItem")
			}
			if !parentMatch {
				return
			}
			href := attribute(node, "href")
			if href == "" {
				return
			}
			chapterURI, err := siteURL(uri, href)
			if err != nil {
				return
			}
			title := cleanText(node)
			if c.kind == "mangahere" {
				if titleNode := descendant(node, func(n *html.Node) bool {
					return n.Type == html.ElementNode && n.DataAtom == atom.P && hasClass(n, "title3")
				}); titleNode != nil {
					title = cleanText(titleNode)
				}
			}
			if c.kind == "mangastream" {
				if titleNode := descendant(node, func(n *html.Node) bool {
					return n.Type == html.ElementNode && n.DataAtom == atom.Span && hasClass(n, "chapternum")
				}); titleNode != nil {
					title = cleanText(titleNode)
				}
			}
			if c.kind == "webtoon" {
				if titleNode := descendant(node, func(n *html.Node) bool {
					return n.Type == html.ElementNode && hasClass(n, "subj")
				}); titleNode != nil {
					title = cleanText(titleNode)
				}
			}
			title = strings.TrimSpace(strings.ReplaceAll(title, bookmark.Title, ""))
			if c.kind == "mangatown" {
				title = stripMangaTitlePrefixFold(title, bookmark.Title)
			}
			if c.kind == "manganel" {
				title = regexp.MustCompile(`(?i)\s+(manga|webtoon|others)\s*$`).ReplaceAllString(title, "")
			}
			if title == "" {
				return
			}
			language := c.defaultLanguage
			if c.kind == "komiku" {
				language = "id"
			}
			if c.kind == "flatmanga" {
				language = flagLanguage(chapterDoc, c.defaultLanguage)
			}
			result = append(result, Chapter{ID: chapterURI, Title: title, Language: language})
		})
	}
	if c.kind == "wordpress" && len(result) == 0 {
		result, err = wordpressChapterList(ctx, client, uri, doc, bookmark, c.defaultLanguage)
		if err != nil {
			return nil, err
		}
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	if c.kind == "webtoon" {
		tags = mergeTags(tags, webtoonGenreTags(doc))
	}
	attachMangaMetadata(result, title, tags)
	if len(c.chapterAugmentRoutes) > 0 {
		result, err = augmentChapterList(ctx, client, bookmark, result, c.chapterAugmentConnectors, c.chapterAugmentRoutes)
		if err != nil {
			return nil, err
		}
	}
	return uniqueChapters(result), nil
}

func (c siteConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	if connectorID, chapterID, ok := decodeFallbackChapterID(chapter.ID); ok {
		provider, found := c.chapterAugmentConnectors[connectorID]
		if !found {
			return nil, fmt.Errorf("chapter augmentation connector %q is not registered", connectorID)
		}
		chapter.ID = chapterID
		return provider.ListPages(ctx, client, chapter)
	}
	if c.id == "komikcast" {
		if isKomikCastV2ChapterID(chapter.ID) {
			return komikcastV2Pages(ctx, client, chapter.ID)
		}
		return mangaStreamPages(ctx, client, chapter.ID)
	}
	if c.id == "zazamanga" {
		return zazaMangaPages(ctx, client, c.base, chapter.ID)
	}
	switch c.kind {
	case "holymanga":
		return holyMangaPages(ctx, client, chapter.ID)
	case "mangahere":
		return mangaHerePages(ctx, client, c.base, chapter.ID)
	case "mangabat":
		return pagesFromHTML(ctx, client, chapter.ID, c.base, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.DataAtom == atom.Img && hasAncestorClass(node, "container-chapter-reader")
		})
	case "mangapill":
		return pagesFromHTML(ctx, client, chapter.ID, c.base, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.DataAtom == atom.Img && hasClass(node, "js-page")
		})
	case "nexustoon":
		return nexusToonPages(ctx, client, chapter.ID)
	case "webtoon":
		return pagesFromHTML(ctx, client, chapter.ID, c.base, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.DataAtom == atom.Img && hasClass(node, "_images")
		})
	case "xoxocomic":
		return xoxocomicPages(ctx, client, chapter.ID)
	case "ocecomic":
		return ocecomicPages(ctx, client, c.base, chapter.ID)
	case "roliascan":
		return roliaScanPages(ctx, client, chapter.ID)
	case "mangadot":
		return mangaDotPages(ctx, client, c.base, chapter.ID)
	case "mangahasu":
		return mangaHasuPages(ctx, client, c.base, chapter.ID)
	case "komiku":
		return pagesFromHTML(ctx, client, chapter.ID, c.base, func(node *html.Node) bool {
			return node.Type == html.ElementNode && (node.DataAtom == atom.Img || node.DataAtom == atom.Source) && hasAncestorID(node, "Baca_Komik")
		})
	case "wordpress":
		return wordpressPages(ctx, client, chapter.ID)
	case "comic-easel":
		return comicEaselPages(ctx, client, chapter.ID)
	case "dynasty":
		return dynastyPages(ctx, client, c.base, chapter.ID)
	case "flatmanga":
		return flatMangaPages(ctx, client, chapter.ID)
	case "mangastream":
		return mangaStreamPages(ctx, client, chapter.ID)
	case "mangatown":
		return mangaTownPages(ctx, client, c.base, chapter.ID)
	case "mangajar":
		return pagesFromHTML(ctx, client, chapter.ID, c.base, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.DataAtom == atom.Source && hasClass(node, "page-image")
		})
	case "mangakatana":
		chapterURL, err := mangaKatanaURL(c.base, chapter.ID)
		if err != nil {
			return nil, err
		}
		return mangaKatanaPages(ctx, client, chapterURL)
	case "komascans":
		return komaScansPages(ctx, client, chapter.ID)
	case "mangafreak":
		return pagesFromHTML(ctx, client, chapter.ID, c.base, func(node *html.Node) bool {
			return node.Type == html.ElementNode && (node.DataAtom == atom.Img || node.DataAtom == atom.Source) && hasAncestorClass(node, "read_image") && (hasClass(node, "mySlides") || hasAncestorClass(node, "mySlides"))
		})
	case "mangareader":
		return mangaReaderPages(ctx, client, chapter.ID)
	case "mangaraw":
		return pagesFromHTML(ctx, client, chapter.ID, c.base, func(node *html.Node) bool {
			if node.Type != html.ElementNode {
				return false
			}
			return (node.DataAtom == atom.Img && hasClass(node, "mgr-page") && hasAncestorID(node, "chapter-reader")) ||
				(node.DataAtom == atom.Source && hasAncestorClass(node, "page-in") && hasAncestorName(node, "section"))
		})
	case "asura":
		return asuraPages(ctx, client, c.base, chapter.ID)
	case "xcomic":
		return xcomicPages(ctx, client, chapter.ID)
	case "mangabuddy":
		return mangaBuddyPages(ctx, client, c.base, chapter.ID)
	case "mangak":
		return mangakPages(ctx, client, c.base, chapter.ID)
	case "comicextra":
		return comicExtraPages(ctx, client, c.base, chapter.ID)
	case "kisscomic":
		uri, err := url.Parse(chapter.ID)
		if err != nil {
			return nil, err
		}
		query := uri.Query()
		query.Set("readType", "1")
		query.Set("quality", "hq")
		uri.RawQuery = query.Encode()
		return pagesFromHTML(ctx, client, uri.String(), c.base, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.DataAtom == atom.Img && hasAncestorID(node, "divImage")
		})
	case "readcomicbooksonline":
		return readComicBooksPages(ctx, client, chapter.ID)
	case "anyacg":
		return anyACGPages(ctx, client, chapter.ID)
	default:
		return mangaNelPages(ctx, client, chapter.ID)
	}
}

func holyMangaChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, base)
	if err != nil {
		return nil, err
	}
	pageCount := 1
	pagePattern := regexp.MustCompile(`(\d+)/?$`)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasClass(node, "next") || !hasAncestorClass(node, "pagination") || !hasAncestorClass(node, "pagination-container") {
			return
		}
		pageURL, parseErr := siteURL(mangaURL, attribute(node, "href"))
		if parseErr != nil {
			return
		}
		parsed, parseErr := url.Parse(pageURL)
		if parseErr != nil {
			return
		}
		match := pagePattern.FindStringSubmatch(parsed.Path)
		if len(match) == 2 {
			if count, parseErr := strconv.Atoi(match[1]); parseErr == nil && count > pageCount && count <= 200 {
				pageCount = count
			}
		}
	})

	chapters := make([]Chapter, 0)
	for page := 1; page <= pageCount; page++ {
		parsed, parseErr := url.Parse(mangaURL)
		if parseErr != nil {
			return nil, parseErr
		}
		parsed.Path = strings.TrimRight(parsed.Path, "/") + fmt.Sprintf("/page-%d/", page)
		pageURL := parsed.String()
		pageDoc := doc
		if page > 1 || pageCount > 1 {
			pageDoc, err = fetchHTML(ctx, client, pageURL, mangaURL)
			if err != nil {
				return nil, fmt.Errorf("read Holy Manga chapter page %d: %w", page, err)
			}
		}
		walk(pageDoc, func(node *html.Node) {
			if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasAncestorID(node, "chapterList") || !hasAncestorClass(node, "chap") {
				return
			}
			href := attribute(node, "href")
			title := strings.TrimSpace(strings.ReplaceAll(cleanText(node), bookmark.Title, ""))
			if href == "" || title == "" {
				return
			}
			if chapterURL, urlErr := siteURL(pageURL, href); urlErr == nil {
				chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "en"})
			}
		})
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("no Holy Manga chapter links found")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func holyMangaPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Source || !hasAncestorClass(node, "chapter-content-inner") {
			return
		}
		source := firstAttribute(node, "data-src", "src")
		if source == "" {
			return
		}
		pageURL, urlErr := siteURL(chapterURL, source)
		if urlErr != nil {
			return
		}
		if parsed, parseErr := url.Parse(pageURL); parseErr == nil && strings.HasSuffix(strings.ToLower(parsed.Path), "cover.png") {
			return
		}
		pages = append(pages, Page{URL: pageURL, Referer: chapterURL})
	})
	return uniquePages(pages), nil
}

func mangaJarChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(mangaURL)
	if err != nil {
		return nil, err
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/chaptersList"
	firstPage := parsed.String()
	firstDoc, err := fetchHTML(ctx, client, firstPage, base)
	if err != nil {
		return nil, err
	}
	pageCount := 1
	walk(firstDoc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasAncestorClass(node, "pagination") {
			return
		}
		if pageURL, err := url.Parse(attribute(node, "href")); err == nil {
			if page, err := strconv.Atoi(pageURL.Query().Get("page")); err == nil && page > pageCount {
				pageCount = page
			}
		}
	})
	result := make([]Chapter, 0)
	for page := 1; page <= pageCount; page++ {
		pageURL := firstPage
		if page > 1 {
			parsedPage, _ := url.Parse(firstPage)
			query := parsedPage.Query()
			query.Set("page", strconv.Itoa(page))
			parsedPage.RawQuery = query.Encode()
			pageURL = parsedPage.String()
		}
		doc := firstDoc
		if page > 1 {
			doc, err = fetchHTML(ctx, client, pageURL, base)
			if err != nil {
				return nil, err
			}
		}
		walk(doc, func(node *html.Node) {
			if node.Type != html.ElementNode || node.DataAtom != atom.A || !(hasClass(node, "chapter-item") || hasAncestorClass(node, "chapter-item")) {
				return
			}
			if href := attribute(node, "href"); href != "" {
				if absolute, err := siteURL(base, href); err == nil {
					result = append(result, Chapter{ID: absolute, Title: cleanText(node), Language: "en"})
				}
			}
		})
	}
	result = uniqueChapters(result)
	title, tags := mangaMetadataFromHTML(firstDoc, bookmark.Title)
	attachMangaMetadata(result, title, tags)
	return result, nil
}

func mangaBuddyChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(mangaURL)
	if err != nil {
		return nil, err
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) == 0 {
		return nil, fmt.Errorf("invalid MangaBuddy manga URL %q", mangaURL)
	}
	apiURL := parsed.Scheme + "://" + parsed.Host + "/api/manga/" + url.PathEscape(segments[len(segments)-1]) + "/chapters?source=detail"
	doc, err := fetchHTML(ctx, client, apiURL, mangaURL)
	if err != nil {
		return nil, err
	}
	result := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		href := attribute(node, "href")
		if href == "" || !strings.Contains(strings.ToLower(href), "chapter") {
			return
		}
		title := cleanText(node)
		if titleNode := descendant(node, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.DataAtom == atom.Strong && hasClass(n, "chapter-title")
		}); titleNode != nil {
			title = cleanText(titleNode)
		}
		if absolute, err := siteURL(base, href); err == nil && title != "" {
			result = append(result, Chapter{ID: absolute, Title: title, Language: "en"})
		}
	})
	if len(result) == 0 {
		return nil, errors.New("no MangaBuddy chapter links found in chapter endpoint")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(result, title, tags)
	return uniqueChapters(result), nil
}

func mangaRawChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(mangaURL)
	if err != nil {
		return nil, err
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/all-chapters/"
	doc, err := fetchHTML(ctx, client, parsed.String(), base)
	if err != nil {
		return nil, err
	}
	languagePattern := regexp.MustCompile(`-([a-z]+)-li`)
	result := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasAncestorClass(node, "chapter-list") {
			return
		}
		href := attribute(node, "href")
		title := cleanText(node)
		if titleNode := descendant(node, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.DataAtom == atom.Strong && hasClass(n, "chapter-title")
		}); titleNode != nil {
			title = cleanText(titleNode)
		}
		match := languagePattern.FindStringSubmatch(title)
		language := "raw"
		if len(match) == 2 {
			language = normalizeMangaRawLanguage(match[1])
			title = languagePattern.ReplaceAllString(title, " ("+language+")")
		}
		if href != "" && title != "" {
			if absolute, err := siteURL(mangaURL, href); err == nil {
				result = append(result, Chapter{ID: absolute, Title: strings.TrimSpace(title), Language: language})
			}
		}
	})
	result = uniqueChapters(result)
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(result, title, tags)
	return result, nil
}

func normalizeMangaRawLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "eng":
		return "en"
	case "ind":
		return "id"
	default:
		return strings.ToLower(strings.TrimSpace(language))
	}
}

func mangaReaderPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Source || attribute(node, "class") != "img-responsive" || !hasAncestorID(node, "all") {
			return
		}
		src := firstAttribute(node, "data-src", "src")
		if decoded, err := base64.StdEncoding.DecodeString(src); err == nil && len(decoded) > 0 {
			src = string(decoded)
		}
		if absolute, err := siteURL(chapterURL, src); err == nil {
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
		}
	})
	return uniquePages(pages), nil
}

func mangaBuddyPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, base)
	if err != nil {
		return nil, err
	}
	var scripts strings.Builder
	walk(doc, func(node *html.Node) {
		if node.Type == html.ElementNode && node.DataAtom == atom.Script && node.FirstChild != nil {
			scripts.WriteString(node.FirstChild.Data)
			scripts.WriteByte('\n')
		}
	})
	source := scripts.String()
	imagesMatch := regexp.MustCompile(`(?s)(?:window\.)?chapImages\s*=\s*['"]([^'"]+)['"]`).FindStringSubmatch(source)
	if len(imagesMatch) != 2 {
		return nil, errors.New("MangaBuddy did not expose its chapter image list")
	}
	mainServer := ""
	if match := regexp.MustCompile(`(?s)(?:window\.)?mainServer\s*=\s*['"]([^'"]*)['"]`).FindStringSubmatch(source); len(match) == 2 {
		mainServer = match[1]
	}
	pages := make([]Page, 0)
	for _, image := range strings.Split(imagesMatch[1], ",") {
		image = strings.TrimSpace(image)
		if mainServer != "" && !strings.HasPrefix(image, "http") {
			image = strings.TrimRight(mainServer, "/") + "/" + strings.TrimLeft(image, "/")
		}
		if absolute, err := siteURL(chapterURL, image); err == nil {
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
		}
	}
	return uniquePages(pages), nil
}

func comicExtraPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	uri, err := url.Parse(chapterURL)
	if err != nil {
		return nil, err
	}
	uri.Path = strings.TrimRight(uri.Path, "/") + "/full"
	return pagesFromHTML(ctx, client, uri.String(), base, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.DataAtom == atom.Source && hasAncestorClass(node, "chapter-container")
	})
}

func readComicBooksPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	var scripts strings.Builder
	walk(doc, func(node *html.Node) {
		if node.Type == html.ElementNode && node.DataAtom == atom.Script && node.FirstChild != nil {
			scripts.WriteString(node.FirstChild.Data)
			scripts.WriteByte('\n')
		}
	})
	pattern := regexp.MustCompile(`(?s)messages\s*=\s*(\[[^\]]+\])\s*;`)
	match := pattern.FindStringSubmatch(scripts.String())
	if len(match) != 2 {
		return nil, errors.New("ComicPunch did not expose its image list")
	}
	var images []string
	if err := json.Unmarshal([]byte(match[1]), &images); err != nil {
		return nil, err
	}
	pages := make([]Page, 0, len(images))
	for _, image := range images {
		if absolute, err := siteURL(chapterURL, image); err == nil {
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
		}
	}
	return uniquePages(pages), nil
}

func anyACGPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	var pageData string
	walk(doc, func(node *html.Node) {
		if pageData == "" && node.Type == html.ElementNode && node.DataAtom == atom.P && attribute(node, "id") == "arraydata" {
			pageData = cleanText(node)
		}
	})
	if pageData == "" {
		return nil, errors.New("AnyACG reader did not expose its image list")
	}
	pages := make([]Page, 0)
	for _, image := range strings.Split(pageData, ",") {
		if absolute, err := siteURL(chapterURL, strings.TrimSpace(image)); err == nil {
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
		}
	}
	return uniquePages(pages), nil
}

func pagesFromHTML(ctx context.Context, client *http.Client, pageURL, referer string, match func(*html.Node) bool) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, pageURL, referer)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if !match(node) {
			return
		}
		if src := firstAttribute(node, "data-src", "data-url", "src", "srcset"); isUsablePageSource(src) {
			if absolute, err := siteURL(pageURL, src); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: pageURL})
			}
		}
	})
	return uniquePages(pages), nil
}

var mangaKatanaImageListPattern = regexp.MustCompile(`(?s)\bthzq\s*=\s*\[([^\]]*)\]`)

func mangaKatanaPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	var scripts strings.Builder
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Script {
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == html.TextNode {
				scripts.WriteString(child.Data)
				scripts.WriteByte('\n')
			}
		}
	})

	pages := make([]Page, 0)
	if match := mangaKatanaImageListPattern.FindStringSubmatch(scripts.String()); len(match) == 2 {
		for _, image := range jsStringPattern.FindAllStringSubmatch(match[1], -1) {
			if len(image) != 2 || !isUsablePageSource(image[1]) {
				continue
			}
			if absolute, err := siteURL(chapterURL, image[1]); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: chapterURL})
			}
		}
	}
	if len(pages) > 0 {
		return uniquePages(pages), nil
	}

	// Keep compatibility with chapter pages that still render image URLs in
	// their DOM, but skip the `data-src="#"` placeholders used by lazy loading.
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Img {
			return
		}
		currentReaderImage := hasClass(node, "chapter-page-img") && hasAncestorClass(node, "chapter-reader")
		legacyReaderImage := hasAncestorID(node, "imgs") && hasAncestorClass(node, "wrap_img")
		if !currentReaderImage && !legacyReaderImage {
			return
		}
		if src := firstAttribute(node, "data-src", "data-url", "srcset", "src"); isUsablePageSource(src) {
			if absolute, err := siteURL(chapterURL, src); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: chapterURL})
			}
		}
	})
	return uniquePages(pages), nil
}

func isUsablePageSource(source string) bool {
	source = strings.TrimSpace(source)
	return source != "" && source != "#" && !strings.HasPrefix(strings.ToLower(source), "javascript:")
}

func wordpressPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	uri, err := url.Parse(chapterURL)
	if err != nil {
		return nil, err
	}
	query := uri.Query()
	query.Set("style", "list")
	uri.RawQuery = query.Encode()
	pages, err := pagesFromHTML(ctx, client, uri.String(), chapterURL, func(node *html.Node) bool {
		if node.Type != html.ElementNode {
			return false
		}
		return (node.DataAtom == atom.Source || node.DataAtom == atom.Img) &&
			(hasAncestorClass(node, "page-break") || hasAncestorClass(node, "blocks-gallery-item") || hasAncestorClass(node, "reading-content") || hasAncestorName(node, "figure"))
	})
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		uri.RawQuery = ""
		return pagesFromHTML(ctx, client, uri.String(), chapterURL, func(node *html.Node) bool {
			return node.Type == html.ElementNode && (node.DataAtom == atom.Source || node.DataAtom == atom.Img) &&
				(hasAncestorClass(node, "page-break") || hasAncestorClass(node, "blocks-gallery-item") || hasAncestorClass(node, "reading-content") || hasAncestorName(node, "figure"))
		})
	}
	return pages, nil
}

func zazaMangaPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	uri, err := url.Parse(chapterURL)
	if err != nil {
		return nil, err
	}
	query := uri.Query()
	query.Set("style", "list")
	uri.RawQuery = query.Encode()

	origin, err := siteURL(base, "/")
	if err != nil {
		return nil, err
	}
	pages, err := pagesFromHTML(ctx, client, uri.String(), origin, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.DataAtom == atom.Img &&
			hasClass(node, "wp-manga-chapter-img") && hasAncestorClass(node, "page-break")
	})
	if err != nil {
		return nil, err
	}
	for i := range pages {
		pages[i].Referer = origin
	}
	return pages, nil
}

func flatMangaPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Source || !hasClass(node, "chapter-img") {
			return
		}
		src := firstAttribute(node, "data-aload", "data-src", "data-srcset", "data-original", "data-pagespeed-lazy-src", "src")
		if decoded, decodeErr := base64.StdEncoding.DecodeString(src); decodeErr == nil && len(decoded) > 0 {
			src = string(decoded)
		}
		if absolute, err := siteURL(chapterURL, src); err == nil {
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
		}
	})
	return uniquePages(pages), nil
}

func mangaStreamPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	var scripts strings.Builder
	walk(doc, func(node *html.Node) {
		if node.Type == html.ElementNode && node.DataAtom == atom.Script && node.FirstChild != nil {
			scripts.WriteString(node.FirstChild.Data)
			scripts.WriteByte('\n')
		}
	})
	if raw, ok := extractJSONArray(scripts.String(), `"sources"`); ok {
		var sources []struct {
			Images []string `json:"images"`
		}
		if json.Unmarshal(raw, &sources) == nil && len(sources) > 0 && len(sources[0].Images) > 0 {
			pages := make([]Page, 0, len(sources[0].Images))
			for _, image := range sources[0].Images {
				if absolute, err := siteURL(chapterURL, image); err == nil {
					pages = append(pages, Page{URL: absolute, Referer: chapterURL})
				}
			}
			return uniquePages(pages), nil
		}
	}
	return pagesFromHTML(ctx, client, chapterURL, chapterURL, func(node *html.Node) bool {
		return node.Type == html.ElementNode && (node.DataAtom == atom.Img || node.DataAtom == atom.Source) &&
			(hasAncestorID(node, "readerarea") || hasAncestorClass(node, "reader-area") || hasAncestorClass(node, "main-reading-area") || hasAncestorClass(node, "chapter-image"))
	})
}

func mangaTownPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, base)
	if err != nil {
		return nil, err
	}
	pageURLs := make([]string, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Option || !hasAncestorClass(node, "page_select") {
			return
		}
		value := attribute(node, "value")
		if value == "" || strings.HasSuffix(value, "featured.html") {
			return
		}
		if absolute, err := siteURL(chapterURL, value); err == nil {
			pageURLs = append(pageURLs, absolute)
		}
	})
	seenPageURLs := make(map[string]struct{}, len(pageURLs))
	uniquePageURLs := make([]string, 0, len(pageURLs))
	for _, pageURL := range pageURLs {
		if _, exists := seenPageURLs[pageURL]; exists {
			continue
		}
		seenPageURLs[pageURL] = struct{}{}
		uniquePageURLs = append(uniquePageURLs, pageURL)
	}
	pageURLs = uniquePageURLs
	pageResults := make([][]Page, len(pageURLs))
	pageErrors := make([]error, len(pageURLs))
	const pageRequestConcurrency = 4
	workerCount := pageRequestConcurrency
	if workerCount > len(pageURLs) {
		workerCount = len(pageURLs)
	}
	jobs := make(chan int, len(pageURLs))
	var workers sync.WaitGroup
	for worker := 0; worker < workerCount; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				pageURL := pageURLs[index]
				pageDoc, err := fetchHTML(ctx, client, pageURL, base)
				if err != nil {
					pageErrors[index] = err
					continue
				}
				walk(pageDoc, func(node *html.Node) {
					if node.Type != html.ElementNode || (node.DataAtom != atom.Source && node.DataAtom != atom.Img) || attribute(node, "id") != "image" {
						return
					}
					if src := firstAttribute(node, "src", "data-src"); src != "" {
						if absolute, err := siteURL(pageURL, strings.Replace(src, "hakuneko://", "https://", 1)); err == nil {
							pageResults[index] = append(pageResults[index], Page{URL: absolute, Referer: base})
						}
					}
				})
			}
		}()
	}
	for index := range pageURLs {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	result := make([]Page, 0, len(pageURLs))
	for index, pageResult := range pageResults {
		if pageErrors[index] != nil {
			return nil, pageErrors[index]
		}
		result = append(result, pageResult...)
	}
	if len(result) == 0 {
		walk(doc, func(node *html.Node) {
			if node.Type != html.ElementNode || node.DataAtom != atom.Img || !hasClass(node, "image") {
				return
			}
			src := firstAttribute(node, "src", "data-src", "data-original")
			if src == "" {
				return
			}
			if absolute, err := siteURL(chapterURL, strings.Replace(src, "hakuneko://", "https://", 1)); err == nil {
				result = append(result, Page{URL: absolute, Referer: base})
			}
		})
	}
	return uniquePages(result), nil
}

func extractJSONArray(input, marker string) ([]byte, bool) {
	markerStart := strings.Index(input, marker)
	if markerStart < 0 {
		return nil, false
	}
	bracketOffset := strings.IndexByte(input[markerStart+len(marker):], '[')
	if bracketOffset < 0 {
		return nil, false
	}
	start := markerStart + len(marker) + bracketOffset
	depth, inString, escaped := 0, byte(0), false
	for index := start; index < len(input); index++ {
		char := input[index]
		if inString != 0 {
			if escaped {
				escaped = false
			} else if char == '\\' {
				escaped = true
			} else if char == inString {
				inString = 0
			}
			continue
		}
		if char == '"' || char == '\'' {
			inString = char
			continue
		}
		if char == '[' {
			depth++
		} else if char == ']' {
			depth--
			if depth == 0 {
				return []byte(input[start : index+1]), true
			}
		}
	}
	return nil, false
}

func wordpressChapterList(ctx context.Context, client *http.Client, mangaURL string, doc *html.Node, bookmark model.Bookmark, language string) ([]Chapter, error) {
	if chapters := parseWordPressChapters(doc, mangaURL, bookmark.Title, language); len(chapters) > 0 {
		return chapters, nil
	}
	mangaURI, err := url.Parse(mangaURL)
	if err != nil {
		return nil, err
	}
	newEndpoint := mangaURI.ResolveReference(&url.URL{Path: strings.TrimRight(mangaURI.Path, "/") + "/ajax/chapters/"})
	newEndpoint.RawQuery = "t=1"
	if ajaxDoc, requestErr := postHTML(ctx, client, newEndpoint.String(), mangaURL, "", ""); requestErr == nil {
		if chapters := parseWordPressChapters(ajaxDoc, mangaURL, bookmark.Title, language); len(chapters) > 0 {
			return chapters, nil
		}
	}
	dataID := ""
	walk(doc, func(node *html.Node) {
		if dataID == "" && node.Type == html.ElementNode && strings.HasPrefix(attribute(node, "id"), "manga-chapters-holder") {
			dataID = attribute(node, "data-id")
		}
	})
	if dataID != "" {
		legacyEndpoint := mangaURI.ResolveReference(&url.URL{Path: "/wp-admin/admin-ajax.php"})
		body := "action=manga_get_chapters&manga=" + url.QueryEscape(dataID)
		if ajaxDoc, requestErr := postHTML(ctx, client, legacyEndpoint.String(), mangaURL, body, "application/x-www-form-urlencoded"); requestErr == nil {
			if chapters := parseWordPressChapters(ajaxDoc, mangaURL, bookmark.Title, language); len(chapters) > 0 {
				return chapters, nil
			}
		}
	}
	return nil, errors.New("no WordPress chapter links found in page or chapter endpoints")
}

func parseWordPressChapters(doc *html.Node, mangaURL, mangaTitle, language string) []Chapter {
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !(hasClass(node, "wp-manga-chapter") || hasAncestorClass(node, "wp-manga-chapter")) {
			return
		}
		href := attribute(node, "href")
		if href == "" {
			return
		}
		chapterURL, err := siteURL(mangaURL, href)
		if err != nil {
			return
		}
		title := strings.TrimSpace(strings.ReplaceAll(cleanText(node), mangaTitle, ""))
		if title != "" {
			chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: language})
		}
	})
	return chapters
}

func postHTML(ctx context.Context, client *http.Client, address, referer, body, contentType string) (*html.Node, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
	request.Header.Set("Accept", "text/html,application/json,*/*")
	if referer != "" {
		request.Header.Set("Referer", referer)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("chapter endpoint returned HTTP %d", response.StatusCode)
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	return html.Parse(strings.NewReader(string(bodyBytes)))
}

func flagLanguage(doc *html.Node, fallback string) string {
	language := fallback
	walk(doc, func(node *html.Node) {
		if language != fallback || node.Type != html.ElementNode || node.DataAtom != atom.Span {
			return
		}
		for _, class := range strings.Fields(attribute(node, "class")) {
			if !strings.HasPrefix(class, "flag-icon-") {
				continue
			}
			switch strings.TrimPrefix(class, "flag-icon-") {
			case "id":
				language = "id"
			case "us", "gb", "uk":
				language = "en"
			case "jp", "ja":
				language = "ja"
			}
		}
	})
	return language
}

func mangaHasuPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, base)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Source || !hasAncestorClass(node, "img-chapter") {
			return
		}
		if src := firstAttribute(node, "src", "data-src"); src != "" {
			if absolute, err := siteURL(chapterURL, src); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: chapterURL})
			}
		}
	})
	return uniquePages(pages), nil
}

func mangaNelPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || (node.DataAtom != atom.Source && node.DataAtom != atom.Img) || !hasAncestorClass(node, "container-chapter-reader") {
			return
		}
		if src := firstAttribute(node, "data-src", "src"); src != "" {
			if absolute, err := siteURL(chapterURL, src); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: chapterURL})
			}
		}
	})
	return uniquePages(pages), nil
}

var (
	imageCountPattern = regexp.MustCompile(`(?i)imagecount\s*=\s*["']?(\d+)`)
	chapterIDPattern  = regexp.MustCompile(`(?i)chapterid\s*=\s*["']?([^;"'\s]+)`)
	guidKeyPattern    = regexp.MustCompile(`(?i)guidkey\s*=\s*["']([^"']+)["']`)
	barPagesPattern   = regexp.MustCompile(`(?is)newImgs\s*=\s*\[([^\]]+)\]`)
	quotedURLPattern  = regexp.MustCompile(`(?i)(?:https?:)?//[^\s"'<>]+|(?:/|\.\.?/)[^\s"'<>]+\.(?:jpe?g|png|webp|gif)(?:\?[^\s"'<>]*)?`)
	jsStringPattern   = regexp.MustCompile(`['"]([^'"]+)['"]`)
	pageResultPattern = regexp.MustCompile(`(?is)d\s*\[\s*0\s*\]\s*=\s*['"]([^'"]+)['"]`)
	deanPackerCall    = regexp.MustCompile(`(?is)eval\s*\(\s*function\s*\(\s*p\s*,\s*a\s*,\s*c\s*,\s*k\s*,\s*e\s*,\s*d\s*\).*?\}\s*\(\s*`)
	pvalueFirstDouble = regexp.MustCompile(`(?is)\bpvalue\s*=\s*\[\s*"([^"]*)"`)
	pvalueFirstSingle = regexp.MustCompile(`(?is)\bpvalue\s*=\s*\[\s*'([^']*)'`)
	pvalueFirstPrefix = regexp.MustCompile(`(?is)pvalue\s*\[\s*i\s*\]\s*=\s*["']((?:https?:)?//[^"']+)["']\s*\+\s*pvalue\s*\[\s*i\s*\]`)
)

func mangaHerePages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	doc, err := fetchMangaHereHTML(ctx, client, chapterURL, base)
	if err != nil {
		return nil, err
	}
	var scripts strings.Builder
	walk(doc, func(node *html.Node) {
		if node.Type == html.ElementNode && node.DataAtom == atom.Script && node.FirstChild != nil {
			scripts.WriteString(node.FirstChild.Data)
			scripts.WriteByte('\n')
		}
	})
	script := scripts.String()
	if match := barPagesPattern.FindStringSubmatch(script); len(match) == 2 {
		pages := make([]Page, 0)
		for _, item := range jsStringPattern.FindAllStringSubmatch(match[1], -1) {
			if absolute, err := siteURL(chapterURL, item[1]); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: base})
			}
		}
		if len(pages) > 0 {
			return uniquePages(pages), nil
		}
	}
	countMatch := imageCountPattern.FindStringSubmatch(script)
	chapterMatch := chapterIDPattern.FindStringSubmatch(script)
	keyMatch := guidKeyPattern.FindStringSubmatch(script)
	if len(countMatch) == 2 && len(chapterMatch) == 2 {
		count, err := strconv.Atoi(countMatch[1])
		if err != nil || count < 1 || count > 500 {
			return nil, fmt.Errorf("invalid MangaHere page count %q", countMatch[1])
		}
		chapterURI, err := url.Parse(chapterURL)
		if err != nil {
			return nil, err
		}
		endpoint := chapterURI.ResolveReference(&url.URL{Path: "chapterfun.ashx"})
		pages := make([]Page, 0, count)
		key := ""
		if len(keyMatch) == 2 {
			key = keyMatch[1]
		}
		for page := 1; page <= count; page++ {
			requestURL := *endpoint
			query := requestURL.Query()
			query.Set("cid", chapterMatch[1])
			query.Set("page", strconv.Itoa(page))
			query.Set("key", key)
			requestURL.RawQuery = query.Encode()
			payload, err := fetchText(ctx, client, requestURL.String(), chapterURL)
			if err != nil {
				return nil, fmt.Errorf("resolve MangaHere page %d: %w", page, err)
			}
			link, found := mangaHerePageURL(payload)
			if !found {
				return nil, fmt.Errorf("MangaHere did not return image URL for page %d", page)
			}
			absolute, err := siteURL(chapterURL, link)
			if err != nil {
				return nil, err
			}
			pages = append(pages, Page{URL: absolute, Referer: base})
		}
		return pages, nil
	}
	// Some MangaHere chapters expose image tags directly. Use them as a fallback
	// when the legacy page resolver variables are absent.
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Img || !(hasAncestorID(node, "viewer") || hasAncestorID(node, "image")) {
			return
		}
		if src := firstAttribute(node, "data-src", "src"); src != "" {
			if absolute, err := siteURL(chapterURL, src); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: base})
			}
		}
	})
	return uniquePages(pages), nil
}

func mangaHerePageURL(payload string) (string, bool) {
	candidates := []string{payload}
	if unpacked, ok := unpackDeanEdwards(payload); ok && unpacked != payload {
		candidates = append(candidates, unpacked)
	}
	for _, candidate := range candidates {
		if match := pageResultPattern.FindStringSubmatch(candidate); len(match) == 2 {
			return match[1], true
		}
		first := pvalueFirstDouble.FindStringSubmatch(candidate)
		if len(first) != 2 {
			first = pvalueFirstSingle.FindStringSubmatch(candidate)
		}
		if len(first) == 2 {
			if prefix := pvalueFirstPrefix.FindStringSubmatch(candidate); len(prefix) == 2 {
				return prefix[1] + first[1], true
			}
			if strings.HasPrefix(first[1], "http://") || strings.HasPrefix(first[1], "https://") || strings.HasPrefix(first[1], "//") {
				return first[1], true
			}
		}
		links := quotedURLPattern.FindAllString(candidate, -1)
		if len(links) == 1 {
			return links[0], true
		}
	}
	return "", false
}

func unpackDeanEdwards(source string) (string, bool) {
	call := deanPackerCall.FindStringIndex(source)
	if call == nil {
		return source, false
	}
	rest := source[call[1]:]
	packed, rest, ok := readPackedJSString(rest)
	if !ok {
		return source, false
	}
	var radix, count int
	if rest, ok = consumePackedComma(rest); !ok {
		return source, false
	}
	if radix, rest, ok = readPackedInteger(rest); !ok || radix < 2 || radix > 62 {
		return source, false
	}
	if rest, ok = consumePackedComma(rest); !ok {
		return source, false
	}
	if count, rest, ok = readPackedInteger(rest); !ok || count < 0 || count > 10000 {
		return source, false
	}
	if rest, ok = consumePackedComma(rest); !ok {
		return source, false
	}
	dictionary, rest, ok := readPackedJSString(rest)
	if !ok {
		return source, false
	}
	rest = strings.TrimSpace(rest)
	if !strings.HasPrefix(rest, ".split(") {
		return source, false
	}
	delimiter, rest, ok := readPackedJSString(strings.TrimPrefix(rest, ".split("))
	if !ok || !strings.HasPrefix(strings.TrimSpace(rest), ")") {
		return source, false
	}
	words := strings.Split(dictionary, delimiter)
	for tokenIndex := count - 1; tokenIndex >= 0; tokenIndex-- {
		token := packerToken(tokenIndex, radix)
		if tokenIndex >= len(words) || words[tokenIndex] == "" {
			continue
		}
		pattern := regexp.MustCompile(`\b` + regexp.QuoteMeta(token) + `\b`)
		replacement := words[tokenIndex]
		packed = pattern.ReplaceAllStringFunc(packed, func(string) string { return replacement })
	}
	return packed, true
}

func packerToken(value, radix int) string {
	if value == 0 {
		return "0"
	}
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	token := ""
	for value > 0 {
		digit := value % radix
		if digit < len(digits) {
			token = string(digits[digit]) + token
		} else {
			token = string(rune(digit+29)) + token
		}
		value /= radix
	}
	return token
}

func consumePackedComma(input string) (string, bool) {
	input = strings.TrimLeft(input, " \t\r\n")
	if !strings.HasPrefix(input, ",") {
		return input, false
	}
	return input[1:], true
}

func readPackedInteger(input string) (int, string, bool) {
	input = strings.TrimLeft(input, " \t\r\n")
	length := 0
	for length < len(input) && input[length] >= '0' && input[length] <= '9' {
		length++
	}
	if length == 0 {
		return 0, input, false
	}
	value, err := strconv.Atoi(input[:length])
	return value, input[length:], err == nil
}

func readPackedJSString(input string) (string, string, bool) {
	input = strings.TrimLeft(input, " \t\r\n")
	if len(input) < 2 || input[0] != '\'' && input[0] != '"' {
		return "", input, false
	}
	quote := input[0]
	var value strings.Builder
	for index := 1; index < len(input); index++ {
		char := input[index]
		if char == quote {
			return value.String(), input[index+1:], true
		}
		if char != '\\' {
			value.WriteByte(char)
			continue
		}
		index++
		if index >= len(input) {
			return "", input, false
		}
		switch input[index] {
		case '\\', '/', '\'', '"':
			value.WriteByte(input[index])
		case 'b':
			value.WriteByte('\b')
		case 'f':
			value.WriteByte('\f')
		case 'n':
			value.WriteByte('\n')
		case 'r':
			value.WriteByte('\r')
		case 't':
			value.WriteByte('\t')
		case 'v':
			value.WriteByte('\v')
		case '\n':
			// JavaScript permits a backslash-newline continuation.
		case '\r':
			if index+1 < len(input) && input[index+1] == '\n' {
				index++
			}
		case 'x', 'u':
			digits := 2
			if input[index] == 'u' {
				digits = 4
			}
			if index+digits >= len(input) {
				return "", input, false
			}
			code, err := strconv.ParseUint(input[index+1:index+1+digits], 16, 16)
			if err != nil {
				return "", input, false
			}
			index += digits
			runeValue := rune(code)
			if runeValue >= 0xD800 && runeValue <= 0xDBFF && index+7 < len(input) && input[index+1] == '\\' && input[index+2] == 'u' {
				low, err := strconv.ParseUint(input[index+3:index+7], 16, 16)
				if err == nil && low >= 0xDC00 && low <= 0xDFFF {
					runeValue = utf16.DecodeRune(runeValue, rune(low))
					index += 6
				}
			}
			value.WriteRune(runeValue)
		default:
			// JavaScript treats an otherwise unrecognized escape as the escaped character.
			value.WriteByte(input[index])
		}
	}
	return "", input, false
}

type comicKConnector struct {
	apiURL        string
	catalogAPIURL string
	imageBase     string
}

var comicKHIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8}$`)

func (comicKConnector) ID() string { return "comick" }

func comicKSlugWithoutNumericPrefix(slug string) string {
	slug = strings.TrimSpace(slug)
	prefix, suffix, hasSuffix := strings.Cut(slug, "-")
	if !hasSuffix || prefix == "" {
		return slug
	}
	for _, char := range prefix {
		if char < '0' || char > '9' {
			return slug
		}
	}
	return suffix
}

func (c comicKConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	comicID := strings.TrimSpace(bookmark.MangaID)
	if !comicKHIDPattern.MatchString(comicID) {
		items, err := c.SearchManga(ctx, client, comicID)
		if err != nil {
			return nil, fmt.Errorf("resolve ComicK slug %q: %w", comicID, err)
		}
		// Search for an exact slug first. Comick's API may add a numeric
		// ordering prefix (for example, "00-"), which is safe to ignore only
		// as a fallback after exact matches have been ruled out.
		for _, item := range items {
			parsed, parseErr := url.Parse(item.URL)
			if parseErr != nil {
				continue
			}
			if slug, ok := comicKMangaSlug(parsed.Path); ok && strings.EqualFold(slug, comicID) {
				comicID = item.ID
				break
			}
		}
		if !comicKHIDPattern.MatchString(comicID) {
			for _, item := range items {
				parsed, parseErr := url.Parse(item.URL)
				if parseErr != nil {
					continue
				}
				if slug, ok := comicKMangaSlug(parsed.Path); ok && strings.EqualFold(comicKSlugWithoutNumericPrefix(slug), comicKSlugWithoutNumericPrefix(bookmark.MangaID)) {
					comicID = item.ID
					break
				}
			}
		}
		if !comicKHIDPattern.MatchString(comicID) {
			return nil, fmt.Errorf("resolve ComicK slug %q: no exact title HID found", bookmark.MangaID)
		}
	}
	result := make([]Chapter, 0)
	for page := 1; page <= 200; page++ {
		uri, err := url.Parse(strings.TrimRight(c.apiURL, "/") + "/comic/" + url.PathEscape(comicID) + "/chapters")
		if err != nil {
			return nil, err
		}
		query := uri.Query()
		query.Set("page", strconv.Itoa(page))
		uri.RawQuery = query.Encode()
		var response struct {
			Chapters []struct {
				ID     string   `json:"hid"`
				Volume string   `json:"vol"`
				Number string   `json:"chap"`
				Title  string   `json:"title"`
				Lang   string   `json:"lang"`
				Groups []string `json:"group_name"`
			} `json:"chapters"`
		}
		if err := fetchJSONWithHeaders(ctx, client, uri.String(), "https://comick.dev", "https://comick.dev/", &response); err != nil {
			return nil, err
		}
		if len(response.Chapters) == 0 {
			break
		}
		for _, item := range response.Chapters {
			language := strings.ToLower(strings.TrimSpace(item.Lang))
			if language != "en" && language != "id" {
				continue
			}
			parts := make([]string, 0, 3)
			if item.Volume != "" {
				parts = append(parts, "Vol. "+item.Volume)
			}
			if item.Number != "" {
				parts = append(parts, "Ch. "+item.Number)
			}
			if item.Title != "" {
				parts = append(parts, item.Title)
			}
			title := strings.Join(parts, " - ") + " (" + language + ")"
			if len(item.Groups) > 0 {
				title += " [" + strings.Join(item.Groups, ", ") + "]"
			}
			if item.ID != "" {
				result = append(result, Chapter{ID: item.ID, Title: title, Language: language})
			}
		}
	}
	return uniqueChapters(result), nil
}

func (c comicKConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	var response struct {
		Chapter struct {
			Images []struct {
				Key string `json:"b2key"`
			} `json:"md_images"`
		} `json:"chapter"`
	}
	address := strings.TrimRight(c.apiURL, "/") + "/chapter/" + url.PathEscape(chapter.ID)
	if err := fetchJSONWithHeaders(ctx, client, address, "https://comick.dev", "https://comick.dev/", &response); err != nil {
		return nil, err
	}
	if len(response.Chapter.Images) == 0 {
		return nil, errors.New("ComicK returned no chapter page images")
	}
	pages := make([]Page, 0, len(response.Chapter.Images))
	for _, image := range response.Chapter.Images {
		pages = append(pages, Page{URL: strings.TrimRight(c.imageBase, "/") + "/" + strings.TrimLeft(image.Key, "/"), Referer: "https://comick.dev/"})
	}
	return pages, nil
}

type mangaDexConnector struct {
	apiBase string
}

func (mangaDexConnector) ID() string { return "mangadex" }

const mangaDexUserAgent = "HakuNeko-Modern/1.0 (+https://github.com/kokizzu/Hakuneko)"

func (m mangaDexConnector) apiURL(path string) string {
	base := strings.TrimRight(m.apiBase, "/")
	if base == "" {
		base = "https://api.mangadex.org"
	}
	return base + path
}

type mangaDexChapterResponse struct {
	Data []struct {
		ID         string `json:"id"`
		Attributes struct {
			Volume             string `json:"volume"`
			Chapter            string `json:"chapter"`
			Title              string `json:"title"`
			TranslatedLanguage string `json:"translatedLanguage"`
		} `json:"attributes"`
		Relationships []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"relationships"`
	} `json:"data"`
	Total int `json:"total"`
}

type mangaDexMangaMetadataResponse struct {
	Data struct {
		Attributes struct {
			Title map[string]string `json:"title"`
			Tags  []struct {
				Attributes struct {
					Name map[string]string `json:"name"`
				} `json:"attributes"`
			} `json:"tags"`
		} `json:"attributes"`
	} `json:"data"`
}

type mangaDexPagesResponse struct {
	BaseURL string `json:"baseUrl"`
	Chapter struct {
		Hash string   `json:"hash"`
		Data []string `json:"data"`
	} `json:"chapter"`
}

type mangaDexSearchResponse struct {
	Data []struct {
		ID         string `json:"id"`
		Attributes struct {
			Title     map[string]string   `json:"title"`
			AltTitles []map[string]string `json:"altTitles"`
		} `json:"attributes"`
	} `json:"data"`
}

var mangaDexIDPattern = regexp.MustCompile(`[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}`)

// CanonicalMangaDexMangaID returns the stable MangaDex UUID from a raw UUID
// or a title URL. It returns an empty string when the input has no UUID.
func CanonicalMangaDexMangaID(mangaID string) string {
	return strings.ToLower(mangaDexIDPattern.FindString(strings.TrimSpace(mangaID)))
}

func (m mangaDexConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	return m.listChapters(ctx, client, bookmark)
}

func (m mangaDexConnector) listChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	mangaID, err := m.resolveMangaID(ctx, client, bookmark)
	if err != nil {
		return nil, err
	}
	metadataTitle, metadataTags := m.loadMangaMetadata(ctx, client, mangaID, bookmark.Title)
	result := make([]Chapter, 0)
	for offset := 0; ; offset += 100 {
		uri, _ := url.Parse(m.apiURL("/chapter"))
		query := uri.Query()
		query.Set("limit", "100")
		query.Set("offset", strconv.Itoa(offset))
		query.Set("manga", mangaID)
		query.Set("order[volume]", "asc")
		query.Set("order[chapter]", "asc")
		for _, rating := range []string{"safe", "suggestive", "erotica", "pornographic"} {
			query.Add("contentRating[]", rating)
		}
		for _, language := range []string{"en", "id"} {
			query.Add("translatedLanguage[]", language)
		}
		uri.RawQuery = query.Encode()
		var response mangaDexChapterResponse
		if err := fetchMangaDexJSON(ctx, client, uri.String(), "https://mangadex.org", &response); err != nil {
			return nil, err
		}
		for _, item := range response.Data {
			lang := item.Attributes.TranslatedLanguage
			if lang != "en" && lang != "id" {
				continue
			}
			groups := make([]string, 0)
			licensedOnly := true
			for _, relation := range item.Relationships {
				if relation.Type != "scanlation_group" {
					continue
				}
				groups = append(groups, relation.ID)
				if relation.ID != "4f1de6a2-f0c5-4ac5-bce5-02c7dbb67deb" && relation.ID != "8d8ecf83-8d42-4f8c-add8-60963f9f28d9" {
					licensedOnly = false
				}
			}
			if len(groups) > 0 && licensedOnly {
				continue
			}
			parts := make([]string, 0, 3)
			if item.Attributes.Volume != "" {
				parts = append(parts, "Vol."+padChapterNumber(item.Attributes.Volume, 2))
			}
			if item.Attributes.Chapter != "" {
				parts = append(parts, "Ch."+padChapterNumber(item.Attributes.Chapter, 4))
			}
			if item.Attributes.Title != "" {
				parts = append(parts, item.Attributes.Title)
			}
			title := strings.Join(parts, " ")
			if title == "" {
				title = "Chapter " + item.ID
			}
			title += " (" + lang + ")"
			if len(groups) > 0 {
				title += " [" + strings.Join(groups, ", ") + "]"
			}
			result = append(result, Chapter{ID: item.ID, Title: title, Language: lang})
		}
		if offset+len(response.Data) >= response.Total || len(response.Data) == 0 {
			break
		}
	}
	attachMangaMetadata(result, metadataTitle, metadataTags)
	return uniqueChapters(result), nil
}

func (m mangaDexConnector) loadMangaMetadata(ctx context.Context, client *http.Client, mangaID, fallbackTitle string) (string, []string) {
	address := m.apiURL("/manga/") + url.PathEscape(mangaID)
	var response mangaDexMangaMetadataResponse
	if err := fetchMangaDexJSON(ctx, client, address, "https://mangadex.org", &response); err != nil {
		return strings.TrimSpace(fallbackTitle), nil
	}
	title := localizedMangaDexTitle(response.Data.Attributes.Title)
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	tags := make([]string, 0, len(response.Data.Attributes.Tags))
	for _, tag := range response.Data.Attributes.Tags {
		if name := localizedMangaDexTitle(tag.Attributes.Name); name != "" {
			tags = append(tags, name)
		}
	}
	return title, tags
}

func localizedMangaDexTitle(translations map[string]string) string {
	if english := strings.TrimSpace(translations["en"]); english != "" {
		return english
	}
	return firstLocalizedTitle(translations)
}

func (m mangaDexConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	return m.listPages(ctx, client, chapter)
}

func (m mangaDexConnector) listPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	var response mangaDexPagesResponse
	apiURL := m.apiURL("/at-home/server/") + url.PathEscape(chapter.ID)
	if err := fetchMangaDexJSON(ctx, client, apiURL, "https://mangadex.org", &response); err != nil {
		return nil, err
	}
	if response.BaseURL == "" || response.Chapter.Hash == "" || len(response.Chapter.Data) == 0 {
		return nil, errors.New("MangaDex returned no chapter page data")
	}
	pages := make([]Page, 0, len(response.Chapter.Data))
	for _, filename := range response.Chapter.Data {
		pages = append(pages, Page{URL: strings.TrimRight(response.BaseURL, "/") + "/data/" + url.PathEscape(response.Chapter.Hash) + "/" + url.PathEscape(filename), Referer: "https://mangadex.org"})
	}
	return pages, nil
}

func (m mangaDexConnector) resolveMangaID(ctx context.Context, client *http.Client, bookmark model.Bookmark) (string, error) {
	if id := mangaDexIDPattern.FindString(bookmark.MangaID); id != "" {
		return id, nil
	}
	if legacyID, ok := mangaDexLegacyID(bookmark.MangaID); ok {
		resolvedID, err := m.resolveLegacyMangaID(ctx, client, legacyID)
		if err != nil {
			return "", err
		}
		if resolvedID != "" {
			return resolvedID, nil
		}
	}
	title := strings.TrimSpace(bookmark.Title)
	if title == "" {
		return "", fmt.Errorf("bookmark ID %q is not a MangaDex UUID and has no title to search", bookmark.MangaID)
	}
	uri, err := url.Parse(m.apiURL("/manga"))
	if err != nil {
		return "", err
	}
	query := uri.Query()
	query.Set("title", title)
	query.Set("limit", "100")
	uri.RawQuery = query.Encode()
	var response mangaDexSearchResponse
	if err := fetchMangaDexJSON(ctx, client, uri.String(), "https://mangadex.org", &response); err != nil {
		return "", err
	}
	matches := make(map[string]bool)
	for _, item := range response.Data {
		for _, candidate := range item.Attributes.Title {
			if sameMangaDexTitle(candidate, title) {
				matches[item.ID] = true
			}
		}
		for _, altTitle := range item.Attributes.AltTitles {
			for _, candidate := range altTitle {
				if sameMangaDexTitle(candidate, title) {
					matches[item.ID] = true
				}
			}
		}
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("bookmark ID %q has no unique exact MangaDex title match for %q", bookmark.MangaID, title)
	}
	for id := range matches {
		return id, nil
	}
	return "", errors.New("MangaDex exact title match disappeared")
}

func mangaDexLegacyID(raw string) (uint64, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) < 2 || (segments[0] != "title" && segments[0] != "manga") {
		return 0, false
	}
	id, err := strconv.ParseUint(segments[1], 10, 64)
	return id, err == nil && id > 0
}

func (m mangaDexConnector) resolveLegacyMangaID(ctx context.Context, client *http.Client, legacyID uint64) (string, error) {
	payload, err := json.Marshal(struct {
		Type string   `json:"type"`
		IDs  []uint64 `json:"ids"`
	}{Type: "manga", IDs: []uint64{legacyID}})
	if err != nil {
		return "", err
	}
	address := m.apiURL("/legacy/mapping")
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(string(payload)))
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", mangaDexUserAgent)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("resolve legacy MangaDex manga ID %d: %w", legacyID, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("resolve legacy MangaDex manga ID %d: API returned HTTP %d", legacyID, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return "", fmt.Errorf("read legacy MangaDex mapping response: %w", err)
	}
	var result struct {
		Data []struct {
			Attributes struct {
				NewID string `json:"newId"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := decodeJSONResponse(address, body, &result); err != nil {
		return "", err
	}
	if len(result.Data) == 0 {
		return "", nil
	}
	return strings.TrimSpace(result.Data[0].Attributes.NewID), nil
}

func sameMangaDexTitle(left, right string) bool {
	normalize := func(value string) string { return strings.Join(strings.Fields(strings.TrimSpace(value)), " ") }
	return strings.EqualFold(normalize(left), normalize(right))
}

func fetchHTML(ctx context.Context, client *http.Client, address, referer string) (*html.Node, error) {
	body, err := fetchBytes(ctx, client, address, referer, 16<<20)
	if err != nil {
		return nil, err
	}
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse HTML from %s: %w", address, err)
	}
	return doc, nil
}

func isJavaScriptRedirectInterstitial(doc *html.Node) bool {
	title := descendant(doc, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.DataAtom == atom.Title
	})
	if title == nil || !strings.EqualFold(strings.TrimSpace(cleanText(title)), "Loading...") {
		return false
	}
	redirect := false
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Script {
			return
		}
		script := strings.ToLower(cleanText(node))
		if strings.Contains(script, "window.location.replace(") {
			redirect = true
		}
	})
	return redirect
}

func fetchText(ctx context.Context, client *http.Client, address, referer string) (string, error) {
	body, err := fetchBytes(ctx, client, address, referer, 2<<20)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func fetchJSON(ctx context.Context, client *http.Client, address, referer string, result any) error {
	body, err := fetchBytes(ctx, client, address, referer, 24<<20)
	if err != nil {
		return err
	}
	return decodeJSONResponse(address, body, result)
}

func fetchMangaDexJSON(ctx context.Context, client *http.Client, address, referer string, result any) error {
	body, err := fetchBytesWithUserAgent(ctx, client, address, referer, mangaDexUserAgent, 24<<20)
	if err != nil {
		return err
	}
	return decodeJSONResponse(address, body, result)
}

func decodeJSONResponse(address string, body []byte, result any) error {
	if err := json.Unmarshal(body, result); err != nil {
		trimmed := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "<!doctype html") || strings.HasPrefix(lower, "<html") || strings.HasPrefix(lower, "<head") {
			return fmt.Errorf("decode response from %s: received an HTML page instead of JSON; upstream may be returning an edge challenge, block, or rate-limit page", address)
		}
		return fmt.Errorf("decode response from %s: %w", address, err)
	}
	return nil
}

func fetchJSONWithHeaders(ctx context.Context, client *http.Client, address, origin, referer string, result any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
	request.Header.Set("Accept", "application/json,*/*")
	if origin != "" {
		request.Header.Set("X-Origin", origin)
	}
	if referer != "" {
		request.Header.Set("X-Referer", referer)
		request.Header.Set("Referer", referer)
	}
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("request %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("request %s returned HTTP %d", request.URL.Host, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 24<<20))
	if err != nil {
		return err
	}
	return decodeJSONResponse(request.URL.Host, body, result)
}

func fetchBytes(ctx context.Context, client *http.Client, address, referer string, maxSize int64) ([]byte, error) {
	return fetchBytesWithUserAgent(ctx, client, address, referer, "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36", maxSize)
}

func fetchBytesWithUserAgent(ctx context.Context, client *http.Client, address, referer, userAgent string, maxSize int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "text/html,application/json,image/avif,image/webp,*/*")
	if referer != "" {
		request.Header.Set("Referer", referer)
	}
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("request %s returned HTTP %d", request.URL.Host, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxSize {
		return nil, fmt.Errorf("response from %s exceeded %d bytes", request.URL.Host, maxSize)
	}
	return body, nil
}

func siteURL(base, path string) (string, error) {
	root, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	value, err := url.Parse(strings.TrimSpace(path))
	if err != nil {
		return "", err
	}
	return root.ResolveReference(value).String(), nil
}

func walk(node *html.Node, visit func(*html.Node)) {
	if node == nil {
		return
	}
	visit(node)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walk(child, visit)
	}
}

func attribute(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if strings.EqualFold(attr.Key, key) {
			return strings.TrimSpace(attr.Val)
		}
	}
	return ""
}

func firstAttribute(node *html.Node, keys ...string) string {
	for _, key := range keys {
		if value := attribute(node, key); value != "" {
			return value
		}
	}
	return ""
}

func hasClass(node *html.Node, class string) bool {
	for _, value := range strings.Fields(attribute(node, "class")) {
		if value == class {
			return true
		}
	}
	return false
}

func hasAncestorClass(node *html.Node, class string) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if hasClass(parent, class) {
			return true
		}
	}
	return false
}

func hasAncestorID(node *html.Node, id string) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if attribute(parent, "id") == id {
			return true
		}
	}
	return false
}

func hasAncestorName(node *html.Node, name string) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if strings.EqualFold(parent.Data, name) {
			return true
		}
	}
	return false
}

func descendant(node *html.Node, match func(*html.Node) bool) *html.Node {
	var found *html.Node
	walk(node, func(candidate *html.Node) {
		if found == nil && candidate != node && match(candidate) {
			found = candidate
		}
	})
	return found
}

func cleanText(node *html.Node) string {
	var result strings.Builder
	var appendText func(*html.Node)
	appendText = func(current *html.Node) {
		if current.Type == html.TextNode {
			result.WriteString(current.Data)
			result.WriteByte(' ')
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			appendText(child)
		}
	}
	appendText(node)
	return strings.Join(strings.Fields(result.String()), " ")
}

func uniqueChapters(items []Chapter) []Chapter {
	seen := make(map[string]struct{}, len(items))
	result := make([]Chapter, 0, len(items))
	for _, item := range items {
		key := item.ID + "\x00" + item.Language
		if _, found := seen[key]; found {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, item)
	}
	return result
}

func uniquePages(items []Page) []Page {
	seen := make(map[string]struct{}, len(items))
	result := make([]Page, 0, len(items))
	for _, item := range items {
		if _, found := seen[item.URL]; found {
			continue
		}
		seen[item.URL] = struct{}{}
		result = append(result, item)
	}
	return result
}

func padChapterNumber(value string, places int) string {
	parts := strings.Split(value, "-")
	for index, part := range parts {
		part = strings.TrimSpace(part)
		dot := strings.IndexByte(part, '.')
		digits := len(part)
		if dot >= 0 {
			digits = dot
		}
		if missing := places - digits; missing > 0 {
			parts[index] = strings.Repeat("0", missing) + part
		} else {
			parts[index] = part
		}
	}
	return strings.Join(parts, "-")
}
