package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
)

const (
	komikcastCurrentBase = "https://v2.komikcast.ac"
	komikcastLegacyBase  = "https://komikcast.cz"
)

func komikcastCatalogSearch(ctx context.Context, client *http.Client, base, query string) ([]CatalogManga, error) {
	searchURL, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	searchURL.Path = "/index.php"
	params := searchURL.Query()
	params.Set("page", "catalog")
	params.Set("q", strings.TrimSpace(query))
	searchURL.RawQuery = params.Encode()
	doc, err := fetchHTML(ctx, client, searchURL.String(), strings.TrimRight(base, "/"))
	if err != nil {
		return nil, err
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	items := make([]CatalogManga, 0)
	seen := make(map[string]struct{})
	walk(doc, func(card *html.Node) {
		if card.Type != html.ElementNode || card.Data != "article" || !hasClass(card, "explore-card") {
			return
		}
		var resultURL *url.URL
		var resultTitle string
		walk(card, func(node *html.Node) {
			if node.Type != html.ElementNode || node.Data != "a" || resultURL != nil {
				return
			}
			address := attribute(node, "href")
			if address == "" {
				return
			}
			absolute, resolveErr := siteURL(base, address)
			if resolveErr != nil {
				return
			}
			parsed, parseErr := url.Parse(absolute)
			if parseErr != nil || !sourceHostMatches("komikcast", baseURL.Hostname(), parsed.Hostname()) || parsed.Query().Get("comic") == "" {
				return
			}
			if resultTitle == "" {
				if heading := descendant(card, func(child *html.Node) bool {
					return child.Type == html.ElementNode && child.Data == "h2"
				}); heading != nil {
					resultTitle = strings.TrimSpace(cleanText(heading))
				}
			}
			if resultTitle == "" {
				resultTitle = strings.TrimSpace(cleanText(node))
			}
			parsed.Fragment = ""
			parsed.RawQuery = url.Values{"comic": {parsed.Query().Get("comic")}}.Encode()
			resultURL = parsed
		})
		if resultURL == nil || resultTitle == "" {
			return
		}
		canonicalURL := resultURL.String()
		if _, duplicate := seen[canonicalURL]; duplicate {
			return
		}
		seen[canonicalURL] = struct{}{}
		items = append(items, CatalogManga{ID: canonicalURL, Title: resultTitle, URL: canonicalURL})
	})
	sort.Slice(items, func(i, j int) bool {
		left, right := strings.ToLower(items[i].Title), strings.ToLower(items[j].Title)
		if left == right {
			return items[i].ID < items[j].ID
		}
		return left < right
	})
	return items, nil
}

func komikcastV2Chapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := url.Parse(bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	if mangaURL.Query().Get("comic") == "" {
		return nil, errors.New("KomikCast manga URL is missing its comic ID")
	}
	doc, err := fetchHTML(ctx, client, mangaURL.String(), base)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.Data != "a" || !hasClass(node, "chapter-row") {
			return
		}
		href := attribute(node, "href")
		if href == "" {
			return
		}
		chapterURL, resolveErr := siteURL(mangaURL.String(), href)
		if resolveErr != nil {
			return
		}
		chapter, parseErr := url.Parse(chapterURL)
		if parseErr != nil || chapter.Query().Get("chapter") == "" {
			return
		}
		number := strings.TrimSpace(attribute(node, "data-number"))
		title := strings.TrimSpace(cleanText(node))
		if number != "" {
			title = "Chapter " + number
		}
		if title == "" {
			return
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "id"})
	})
	if len(chapters) == 0 {
		return nil, errors.New("KomikCast title page returned no chapters")
	}
	sort.SliceStable(chapters, func(i, j int) bool {
		left, leftOK := komikcastChapterNumber(chapters[i].Title)
		right, rightOK := komikcastChapterNumber(chapters[j].Title)
		if leftOK != rightOK {
			return leftOK
		}
		if leftOK && left != right {
			return left < right
		}
		return chapters[i].ID < chapters[j].ID
	})
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return uniqueChapters(chapters), nil
}

func komikcastChapterNumber(title string) (float64, bool) {
	value := strings.TrimSpace(title)
	if len(value) >= len("chapter") && strings.EqualFold(value[:len("chapter")], "chapter") {
		value = strings.TrimSpace(value[len("chapter"):])
	}
	number, err := strconv.ParseFloat(value, 64)
	return number, err == nil
}

func komikcastV2Pages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	parsedChapter, err := url.Parse(chapterURL)
	if err != nil {
		return nil, err
	}
	if parsedChapter.Query().Get("chapter") == "" {
		return nil, errors.New("KomikCast chapter URL is missing its chapter ID")
	}
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.Data != "img" {
			return
		}
		if !hasAncestorClass(node, "reading-pages") {
			return
		}
		if attribute(node, "data-page") == "" && attribute(node, "data-reader-src") == "" {
			return
		}
		address := firstAttribute(node, "data-reader-src", "data-proxy-src", "data-source-src", "src")
		if address == "" {
			return
		}
		pageURL, resolveErr := siteURL(chapterURL, address)
		if resolveErr == nil {
			pages = append(pages, Page{URL: pageURL, Referer: chapterURL})
		}
	})
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, fmt.Errorf("KomikCast chapter %s returned no reader images", parsedChapter.Query().Get("chapter"))
	}
	return pages, nil
}

func isKomikCastV2MangaID(mangaID string) bool {
	parsed, err := url.Parse(mangaID)
	return err == nil && parsed.Query().Get("comic") != ""
}

func isKomikCastV2ChapterID(chapterID string) bool {
	parsed, err := url.Parse(chapterID)
	return err == nil && parsed.Query().Get("chapter") != ""
}
