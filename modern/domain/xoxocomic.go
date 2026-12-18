package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var xoxocomicIssuePathPattern = regexp.MustCompile(`(?i)/issue-(\d+)/?$`)

func xoxocomicChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	seriesURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	seriesURI, err := url.Parse(seriesURL)
	if err != nil {
		return nil, err
	}
	seriesPath := strings.TrimRight(seriesURI.Path, "/")
	doc, err := fetchHTML(ctx, client, seriesURL, base)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		chapterURL, err := siteURL(seriesURL, attribute(node, "href"))
		if err != nil {
			return
		}
		chapterURI, err := url.Parse(chapterURL)
		if err != nil {
			return
		}
		if !strings.EqualFold(chapterURI.Host, seriesURI.Host) {
			return
		}
		if !strings.HasPrefix(strings.TrimRight(chapterURI.Path, "/"), seriesPath+"/") {
			return
		}
		match := xoxocomicIssuePathPattern.FindStringSubmatch(chapterURI.Path)
		if len(match) != 2 {
			return
		}
		title := strings.TrimSpace(cleanText(node))
		if title == "" {
			title = "Issue #" + match[1]
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "en"})
	})
	chapters = uniqueChapters(chapters)
	sort.SliceStable(chapters, func(i, j int) bool {
		left, _ := xoxocomicIssueNumber(chapters[i].ID)
		right, _ := xoxocomicIssueNumber(chapters[j].ID)
		return left < right
	})
	if len(chapters) == 0 {
		return nil, errors.New("Xoxocomic series page has no issue links")
	}
	title, tags := xoxocomicSeriesMetadata(doc, bookmark.Title)
	for index := range chapters {
		issueNumber, ok := xoxocomicIssueNumber(chapters[index].ID)
		if !ok || !xoxocomicNavigationLabel(chapters[index].Title) {
			continue
		}
		seriesTitle := strings.TrimSpace(title)
		if seriesTitle == "" {
			seriesTitle = strings.TrimSpace(bookmark.Title)
		}
		chapters[index].Title = seriesTitle + " Issue #" + strconv.Itoa(issueNumber)
	}
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func xoxocomicNavigationLabel(title string) bool {
	title = strings.TrimSpace(title)
	return strings.EqualFold(title, "Start Reading") || strings.EqualFold(title, "Latest Issue")
}

func xoxocomicIssueNumber(rawURL string) (int, bool) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return 0, false
	}
	match := xoxocomicIssuePathPattern.FindStringSubmatch(parsed.Path)
	if len(match) != 2 {
		return 0, false
	}
	number, err := strconv.Atoi(match[1])
	return number, err == nil
}

func xoxocomicSeriesMetadata(doc *html.Node, fallbackTitle string) (string, []string) {
	title, tags := mangaMetadataFromHTML(doc, fallbackTitle)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Script || !strings.EqualFold(attribute(node, "type"), "application/ld+json") {
			return
		}
		var metadata struct {
			Type  string          `json:"@type"`
			Name  string          `json:"name"`
			Genre json.RawMessage `json:"genre"`
		}
		if json.Unmarshal([]byte(cleanText(node)), &metadata) != nil || !strings.EqualFold(metadata.Type, "ComicSeries") {
			return
		}
		if value := strings.TrimSpace(metadata.Name); value != "" {
			title = value
		}
		var genre string
		if json.Unmarshal(metadata.Genre, &genre) == nil {
			for _, value := range strings.Split(genre, ",") {
				tags = append(tags, strings.TrimSpace(value))
			}
			return
		}
		var genres []string
		if json.Unmarshal(metadata.Genre, &genres) == nil {
			tags = append(tags, genres...)
		}
	})
	return title, mergeTags(tags)
}

func xoxocomicPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	issueURI, err := url.Parse(chapterURL)
	if err != nil {
		return nil, err
	}
	issueURI.Path = strings.TrimRight(issueURI.Path, "/") + "/all"
	doc, err := fetchHTML(ctx, client, issueURI.String(), chapterURL)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Img || !hasAncestorClass(node, "page-chapter") {
			return
		}
		source := firstAttribute(node, "data-original", "data-src", "src")
		if !isUsablePageSource(source) {
			return
		}
		absolute, err := siteURL(issueURI.String(), source)
		if err != nil {
			return
		}
		pages = append(pages, Page{URL: absolute, Referer: chapterURL})
	})
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("Xoxocomic issue page has no page images")
	}
	return pages, nil
}
