package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	komaScansWornAndTornMangaURL = "https://komascans.com/en/series/worn-and-torn-newbie"
	asuraWornAndTornMangaSlug    = "worn-and-torn-newbie-ce13e3a9"
)

func komaScansChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	if komaScansSeriesSlug(mangaURL) == "" {
		return nil, errors.New("KOMA Scans manga URL does not contain a series slug")
	}
	firstDoc, err := fetchHTML(ctx, client, mangaURL, mangaURL)
	if err != nil {
		return nil, err
	}

	chapters := make([]Chapter, 0)
	queuedPages := []int{1}
	seenPages := make(map[int]struct{})
	for len(queuedPages) > 0 {
		page := queuedPages[0]
		queuedPages = queuedPages[1:]
		if _, found := seenPages[page]; found {
			continue
		}
		seenPages[page] = struct{}{}
		pageURL := komaScansChapterListURL(mangaURL, page)
		doc := firstDoc
		if page > 1 {
			doc, err = fetchHTML(ctx, client, pageURL, mangaURL)
			if err != nil {
				return nil, fmt.Errorf("read KOMA Scans chapter-list page %d: %w", page, err)
			}
		}
		walk(doc, func(node *html.Node) {
			if node.Type != html.ElementNode || node.DataAtom != atom.A {
				return
			}
			href := strings.TrimSpace(attribute(node, "href"))
			if href == "" {
				return
			}
			chapterURL, urlErr := siteURL(pageURL, href)
			if urlErr != nil {
				return
			}
			parsedChapterURL, parseErr := url.Parse(chapterURL)
			if parseErr != nil {
				return
			}
			if strings.EqualFold(attribute(node, "data-koma-chapter-navigation"), "document") && komaScansResourceBelongsToSeries(mangaURL, chapterURL, "read") {
				chapters = append(chapters, Chapter{
					ID: chapterURL, Title: komaScansChapterTitle(chapterURL), Language: "en",
				})
				return
			}
			if !komaScansResourceBelongsToSeries(mangaURL, chapterURL, "series") {
				return
			}
			if nextPage, parseErr := strconv.Atoi(parsedChapterURL.Query().Get("chapters")); parseErr == nil && nextPage > 1 && nextPage <= 20 {
				if _, found := seenPages[nextPage]; !found {
					queuedPages = append(queuedPages, nextPage)
				}
			}
		})
	}

	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("no KOMA Scans chapter links found")
	}
	title, tags := mangaMetadataFromHTML(firstDoc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func komaScansSeriesSlug(mangaURL string) string {
	parsed, err := url.Parse(mangaURL)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index := 0; index+1 < len(parts); index++ {
		if parts[index] == "series" {
			return parts[index+1]
		}
	}
	return ""
}

func komaScansResourceBelongsToSeries(mangaURL, resourceURL, section string) bool {
	manga, err := url.Parse(mangaURL)
	if err != nil {
		return false
	}
	resource, err := url.Parse(resourceURL)
	if err != nil || normalizeSourceHost(resource.Hostname()) != normalizeSourceHost(manga.Hostname()) {
		return false
	}
	seriesSlug := komaScansSeriesSlug(mangaURL)
	if seriesSlug == "" {
		return false
	}
	parts := strings.Split(strings.Trim(resource.Path, "/"), "/")
	for index := 0; index+1 < len(parts); index++ {
		if parts[index] != section || !strings.EqualFold(parts[index+1], seriesSlug) {
			continue
		}
		if section == "read" && index+2 >= len(parts) {
			return false
		}
		return true
	}
	return false
}

func komaScansChapterListURL(mangaURL string, page int) string {
	parsed, err := url.Parse(mangaURL)
	if err != nil {
		return mangaURL
	}
	query := parsed.Query()
	if page <= 1 {
		query.Del("chapters")
	} else {
		query.Set("chapters", strconv.Itoa(page))
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func komaScansChapterTitle(chapterURL string) string {
	parsed, err := url.Parse(chapterURL)
	if err != nil {
		return "Chapter"
	}
	slug := path.Base(strings.TrimRight(parsed.Path, "/"))
	if strings.HasPrefix(slug, "chapter-") {
		return "Chapter " + strings.TrimPrefix(slug, "chapter-")
	}
	return strings.ToUpper(slug[:1]) + strings.ReplaceAll(slug[1:], "-", " ")
}

func komaScansPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	return pagesFromHTML(ctx, client, chapterURL, chapterURL, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.DataAtom == atom.Img && hasAncestorClass(node, "reader-media-page")
	})
}

func isWornAndTornAsuraBookmark(bookmark model.Bookmark) bool {
	return strings.Contains(strings.ToLower(bookmark.MangaID), "worn-and-torn-newbie") || strings.EqualFold(strings.TrimSpace(bookmark.Title), "Worn and Torn Newbie")
}

func wornAndTornKomaChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	alternate := model.Bookmark{
		Connector: "komascans",
		MangaID:   komaScansWornAndTornMangaURL,
		Title:     bookmark.Title,
	}
	chapters, err := komaScansChapters(ctx, client, "https://komascans.com", alternate)
	if err != nil {
		return nil, fmt.Errorf("KOMA Scans fallback for Worn and Torn Newbie: %w", err)
	}
	for index := range chapters {
		parsed, parseErr := url.Parse(chapters[index].ID)
		if parseErr != nil {
			continue
		}
		slug := strings.TrimPrefix(path.Base(parsed.Path), "chapter-")
		if slug == "" || slug == "." {
			continue
		}
		chapters[index].ID = "https://asurascans.com/comics/" + asuraWornAndTornMangaSlug + "/chapter/" + slug
		chapters[index].Title = "Chapter " + slug
	}
	return uniqueChapters(chapters), nil
}

func wornAndTornKomaChapterURL(asuraChapterURL string) (string, bool) {
	parsed, err := url.Parse(asuraChapterURL)
	if err != nil || normalizeSourceHost(parsed.Hostname()) != "asurascans.com" {
		return "", false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "comics" || parts[1] != asuraWornAndTornMangaSlug || parts[2] != "chapter" || parts[3] == "" {
		return "", false
	}
	return "https://komascans.com/en/read/worn-and-torn-newbie/chapter-" + url.PathEscape(parts[3]), true
}
