package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	dynastySeriesPathPattern  = regexp.MustCompile(`^/series/[A-Za-z0-9_-]+/?$`)
	dynastyChapterPathPattern = regexp.MustCompile(`^/chapters/[A-Za-z0-9_-]+/?$`)
	dynastyPagesPattern       = regexp.MustCompile(`(?s)\bvar\s+pages\s*=\s*(\[.*?\])\s*;`)
)

type dynastyPageRecord struct {
	Image string `json:"image"`
}

func dynastyChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := dynastyPageURL(base, bookmark.MangaID, dynastySeriesPathPattern)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL.String(), base)
	if err != nil {
		return nil, err
	}
	title, tags := dynastyMetadata(doc, bookmark.Title)
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasClass(node, "name") || !hasAncestorClass(node, "chapter-list") {
			return
		}
		chapterURL, parseErr := dynastyPageURL(base, attribute(node, "href"), dynastyChapterPathPattern)
		if parseErr != nil {
			return
		}
		chapterTitle := cleanText(node)
		if chapterTitle == "" {
			return
		}
		chapters = append(chapters, Chapter{
			ID:       chapterURL.String(),
			Title:    chapterTitle,
			Language: "en",
		})
	})
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("Dynasty series has no chapter links")
	}
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func dynastyPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	chapterURI, err := dynastyPageURL(base, chapterURL, dynastyChapterPathPattern)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, chapterURI.String(), base)
	if err != nil {
		return nil, err
	}
	var pageRecords []dynastyPageRecord
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Script {
			return
		}
		match := dynastyPagesPattern.FindStringSubmatch(cleanText(node))
		if len(match) != 2 {
			return
		}
		var parsed []dynastyPageRecord
		if json.Unmarshal([]byte(match[1]), &parsed) == nil && len(parsed) > len(pageRecords) {
			pageRecords = parsed
		}
	})
	if len(pageRecords) == 0 {
		return nil, errors.New("Dynasty chapter has no page entries")
	}
	pages := make([]Page, 0, len(pageRecords))
	for _, record := range pageRecords {
		if strings.TrimSpace(record.Image) == "" {
			continue
		}
		pageURL, parseErr := dynastyPageURL(base, record.Image, nil)
		if parseErr != nil {
			return nil, fmt.Errorf("resolve Dynasty page image: %w", parseErr)
		}
		pages = append(pages, Page{URL: pageURL.String(), Referer: chapterURI.String()})
	}
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("Dynasty chapter has no valid page images")
	}
	return pages, nil
}

func dynastyPageURL(base, rawURL string, pathPattern *regexp.Regexp) (*url.URL, error) {
	baseURL, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	pageURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if !pageURL.IsAbs() {
		pageURL = baseURL.ResolveReference(pageURL)
	}
	if pageURL.Scheme != baseURL.Scheme || pageURL.User != nil || normalizeSourceHost(pageURL.Hostname()) != normalizeSourceHost(baseURL.Hostname()) || pageURL.Port() != baseURL.Port() {
		return nil, errors.New("Dynasty URL must use the source host over HTTP or HTTPS")
	}
	if pathPattern != nil && !pathPattern.MatchString(pageURL.Path) {
		return nil, errors.New("Dynasty URL has an unsupported page path")
	}
	pageURL.Fragment = ""
	if pathPattern != nil {
		pageURL.RawQuery = ""
	}
	return pageURL, nil
}

func dynastyMetadata(doc *html.Node, fallbackTitle string) (string, []string) {
	title := ""
	var tags []string
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode {
			return
		}
		if title == "" && node.DataAtom == atom.B && hasAncestorClass(node, "tag-title") {
			title = cleanText(node)
		}
		if node.DataAtom == atom.A && hasAncestorClass(node, "tag-tags") && strings.HasPrefix(attribute(node, "href"), "/tags/") {
			if tag := cleanText(node); plausibleMangaTag(tag) {
				tags = append(tags, tag)
			}
		}
	})
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	return title, mergeTags(tags)
}
