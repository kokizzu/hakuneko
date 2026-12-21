package domain

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var asuraRelativeAgeSuffix = regexp.MustCompile(`(?i)\s+(?:(?:\d+\s+(?:seconds?|minutes?|hours?|days?|weeks?|months?|years?)\s+ago)|(?:last\s+(?:week|month|year)))\s*$`)

// CleanAsuraChapterTitle removes relative-age text that Asura appends to chapter links.
func CleanAsuraChapterTitle(title string) string {
	return strings.TrimSpace(asuraRelativeAgeSuffix.ReplaceAllString(title, ""))
}

func asuraMangaURL(base, mangaID string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(mangaID))
	if err != nil {
		return "", err
	}
	slug := path.Base(strings.TrimRight(parsed.Path, "/"))
	if slug == "." || slug == "/" || slug == "" {
		return "", errors.New("Asura bookmark has no manga slug")
	}
	return siteURL(base, "/comics/"+url.PathEscape(slug))
}

func asuraChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := asuraMangaURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, base)
	if err != nil {
		if isWornAndTornAsuraBookmark(bookmark) {
			return wornAndTornKomaChapters(ctx, client, bookmark)
		}
		return nil, err
	}
	mangaSlug := path.Base(strings.TrimRight(mangaURL, "/"))
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		href := attribute(node, "href")
		parsed, err := url.Parse(href)
		if err != nil {
			return
		}
		parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if len(parts) < 4 || parts[0] != "comics" || parts[2] != "chapter" || parts[3] == "" {
			return
		}
		if parts[1] != mangaSlug && !strings.HasPrefix(parts[1], mangaSlug+"-") {
			return
		}
		chapterURL, err := siteURL(mangaURL, href)
		if err != nil {
			return
		}
		title := CleanAsuraChapterTitle(cleanText(node))
		if title == "" {
			title = "Chapter " + parts[3]
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "en"})
	})
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		if isWornAndTornAsuraBookmark(bookmark) {
			return wornAndTornKomaChapters(ctx, client, bookmark)
		}
		return nil, errors.New("Asura series page has no chapter links")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func asuraPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	if alternateURL, ok := wornAndTornKomaChapterURL(chapterURL); ok {
		return komaScansPages(ctx, client, alternateURL)
	}
	doc, err := fetchHTML(ctx, client, chapterURL, base)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || (node.DataAtom != atom.Img && node.DataAtom != atom.Source) {
			return
		}
		for _, name := range []string{"src", "data-src", "data-lazy-src", "data-original", "srcset"} {
			value := strings.TrimSpace(attribute(node, name))
			if value == "" {
				continue
			}
			if name == "srcset" {
				value = strings.TrimSpace(strings.Split(value, ",")[0])
				fields := strings.Fields(value)
				if len(fields) == 0 {
					continue
				}
				value = fields[0]
			}
			absolute, err := safeRemoteURL(chapterURL, value)
			if err != nil {
				continue
			}
			parsed, err := url.Parse(absolute)
			if err != nil || !strings.Contains(parsed.Path, "/asura-images/chapters/") {
				continue
			}
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
			break
		}
	})
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("Asura chapter page has no chapter images")
	}
	return pages, nil
}
