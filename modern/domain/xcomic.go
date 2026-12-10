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

var xcomicPageURLPattern = regexp.MustCompile(`https?://i[0-9]+\.img[0-9]+\.org/[^\s"'<>]+`)
var xcomicImageHostPattern = regexp.MustCompile(`^i[0-9]+\.img[0-9]+\.org$`)

func xcomicSourceURL(base, mangaID string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(mangaID))
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 2 || (parts[0] != "source" && parts[0] != "title") || parts[1] == "" {
		return "", errors.New("XComic bookmark must point to a title page")
	}
	return siteURL(base, "/"+parts[0]+"/"+url.PathEscape(parts[1]))
}

func xcomicChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	sourceURL, err := xcomicSourceURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, sourceURL, base)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		parsed, err := url.Parse(attribute(node, "href"))
		if err != nil {
			return
		}
		parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if len(parts) != 2 || parts[0] != "chapter" || parts[1] == "" {
			return
		}
		chapterURL, err := siteURL(base, parsed.String())
		if err != nil {
			return
		}
		title := strings.Join(strings.Fields(cleanText(node)), " ")
		if title == "" {
			return
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "en"})
	})
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("XComic source page has no chapter links")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	for _, suffix := range []string{" :: COMIK.TO", " :: XCOMIC.ME"} {
		if strings.HasSuffix(strings.ToUpper(title), strings.ToUpper(suffix)) {
			title = strings.TrimSpace(title[:len(title)-len(suffix)])
			break
		}
	}
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func xcomicPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	doc, err := fetchHTML(ctx, client, chapterURL, chapterURL)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	addURL := func(raw string) {
		raw = strings.TrimRight(strings.TrimSpace(raw), `\,;)]}`)
		parsed, err := url.Parse(raw)
		if err != nil || !isXcomicPageImage(parsed) {
			return
		}
		pages = append(pages, Page{URL: parsed.String(), Referer: chapterURL})
	}
	walk(doc, func(node *html.Node) {
		if node.Type == html.TextNode {
			for _, match := range xcomicPageURLPattern.FindAllString(node.Data, -1) {
				addURL(match)
			}
		}
		if node.Type != html.ElementNode || node.DataAtom != atom.Img {
			return
		}
		for _, name := range []string{"src", "data-src", "data-original", "data-lazy-src"} {
			if value := attribute(node, name); value != "" {
				if absolute, err := safeRemoteURL(chapterURL, value); err == nil {
					addURL(absolute)
				}
			}
		}
	})
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("XComic chapter page has no reader images")
	}
	return pages, nil
}

func isXcomicPageImage(parsed *url.URL) bool {
	if parsed == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || !xcomicImageHostPattern.MatchString(strings.ToLower(parsed.Hostname())) {
		return false
	}
	switch strings.ToLower(path.Ext(parsed.Path)) {
	case ".avif", ".jpg", ".jpeg", ".png", ".webp":
		return true
	default:
		return false
	}
}
