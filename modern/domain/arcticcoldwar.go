package domain

import (
	"context"
	"errors"
	"fmt"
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

type arcticColdWarConnector struct {
	base string
}

type arcticColdWarSearchItem struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

var (
	arcticColdWarChapterTitlePattern = regexp.MustCompile(`(?i)^(.+?)\s+chapter\s+(\d+(?:\.\d+)?)$`)
	arcticColdWarChapterPathPattern  = regexp.MustCompile(`(?i)^/manga/(?:arctic-cold-war|frozen-frontiers)-chapter-\d+(?:-\d+)?/?$`)
	arcticColdWarPagePathPattern     = regexp.MustCompile(`(?i)^/file/(?:[^/]+/)+chapter-\d+/\d+\.webp$`)
)

func (c arcticColdWarConnector) ID() string { return "arcticcoldwar" }

func (c arcticColdWarConnector) SearchManga(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	items, err := c.search(ctx, client, query)
	if err != nil {
		return nil, err
	}
	queryFolded := strings.ToLower(query)
	seen := make(map[string]struct{})
	results := make([]CatalogManga, 0, 1)
	for _, item := range items {
		seriesTitle, _, ok := arcticColdWarChapterParts(item.Title)
		if !ok || !strings.Contains(strings.ToLower(seriesTitle), queryFolded) {
			continue
		}
		chapterURL, ok := c.chapterURL(item.URL)
		if !ok {
			continue
		}
		key := strings.ToLower(seriesTitle)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		results = append(results, CatalogManga{ID: chapterURL, Title: seriesTitle, URL: chapterURL})
	}
	sort.Slice(results, func(i, j int) bool {
		return strings.ToLower(results[i].Title) < strings.ToLower(results[j].Title)
	})
	return results, nil
}

func (c arcticColdWarConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	seriesTitle := strings.TrimSpace(bookmark.Title)
	if seriesTitle == "" {
		return nil, errors.New("Arctic Cold War bookmark has no title")
	}
	if match := arcticColdWarChapterTitlePattern.FindStringSubmatch(seriesTitle); len(match) == 3 {
		seriesTitle = strings.TrimSpace(match[1])
	}
	items, err := c.search(ctx, client, seriesTitle)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0, len(items))
	for _, item := range items {
		itemSeriesTitle, chapterNumber, ok := arcticColdWarChapterParts(item.Title)
		if !ok || !strings.EqualFold(itemSeriesTitle, seriesTitle) {
			continue
		}
		chapterURL, ok := c.chapterURL(item.URL)
		if !ok {
			continue
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: "Chapter " + chapterNumber, Language: "en"})
	}
	chapters = uniqueChapters(chapters)
	sort.SliceStable(chapters, func(i, j int) bool {
		left, _ := strconv.ParseFloat(strings.TrimPrefix(chapters[i].Title, "Chapter "), 64)
		right, _ := strconv.ParseFloat(strings.TrimPrefix(chapters[j].Title, "Chapter "), 64)
		if left == right {
			return chapters[i].ID < chapters[j].ID
		}
		return left < right
	})
	return chapters, nil
}

func (c arcticColdWarConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	chapterURL, err := siteURL(c.base, chapter.ID)
	if err != nil {
		return nil, err
	}
	if _, ok := c.chapterURL(chapterURL); !ok {
		return nil, errors.New("invalid Arctic Cold War chapter URL")
	}
	pages, err := pagesFromHTML(ctx, client, chapterURL, strings.TrimRight(c.base, "/")+"/", func(node *html.Node) bool {
		inReader := hasAncestorClass(node, "entry-content") || hasAncestorClass(node, "separator") || hasAncestorClass(node, "wp-block-image")
		if node.Type != html.ElementNode || node.DataAtom != atom.Img || !inReader {
			return false
		}
		source := firstAttribute(node, "data-src", "data-url", "src", "srcset")
		parsed, parseErr := url.Parse(strings.TrimSpace(source))
		return parseErr == nil && arcticColdWarPagePathPattern.MatchString(parsed.Path)
	})
	if err != nil {
		return nil, arcticColdWarError(chapterURL, err)
	}
	if len(pages) == 0 {
		return nil, errors.New("no Arctic Cold War chapter images found")
	}
	return pages, nil
}

func (c arcticColdWarConnector) search(ctx context.Context, client *http.Client, query string) ([]arcticColdWarSearchItem, error) {
	base := strings.TrimRight(c.base, "/")
	if base == "" {
		base = "https://arcticcoldwar.com"
	}
	address, err := url.Parse(base + "/wp-json/wp/v2/search")
	if err != nil {
		return nil, err
	}
	all := make([]arcticColdWarSearchItem, 0)
	for page := 1; page <= 20; page++ {
		queryValues := address.Query()
		queryValues.Set("search", query)
		queryValues.Set("per_page", "100")
		queryValues.Set("page", strconv.Itoa(page))
		address.RawQuery = queryValues.Encode()
		var items []arcticColdWarSearchItem
		if err := fetchJSON(ctx, client, address.String(), base+"/", &items); err != nil {
			return nil, err
		}
		all = append(all, items...)
		if len(items) < 100 {
			break
		}
	}
	return all, nil
}

func (c arcticColdWarConnector) chapterURL(raw string) (string, bool) {
	base, err := url.Parse(c.base)
	if err != nil || base.Hostname() == "" {
		base, _ = url.Parse("https://arcticcoldwar.com")
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	parsed = base.ResolveReference(parsed)
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || !sourceHostMatches("arcticcoldwar", base.Hostname(), parsed.Hostname()) || !arcticColdWarChapterPathPattern.MatchString(parsed.Path) {
		return "", false
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), true
}

func arcticColdWarChapterParts(title string) (seriesTitle, number string, ok bool) {
	match := arcticColdWarChapterTitlePattern.FindStringSubmatch(strings.TrimSpace(title))
	if len(match) != 3 {
		return "", "", false
	}
	return strings.TrimSpace(match[1]), strings.TrimSpace(match[2]), true
}

func arcticColdWarError(chapterURL string, err error) error {
	return fmt.Errorf("read Arctic Cold War chapter %s: %w", chapterURL, err)
}
