package domain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const ocecomicMaxHTMLBytes = 16 << 20

func ocecomicCatalogSearch(ctx context.Context, client *http.Client, base, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	root, err := url.Parse(strings.TrimRight(base, "/") + "/")
	if err != nil {
		return nil, err
	}
	form := url.Values{"q": {query}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, root.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", browserUserAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Referer", root.String())
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("OceComic search request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("OceComic search returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, ocecomicMaxHTMLBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read OceComic search response: %w", err)
	}
	if int64(len(body)) > ocecomicMaxHTMLBytes {
		return nil, fmt.Errorf("OceComic search response exceeded %d bytes", ocecomicMaxHTMLBytes)
	}
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse OceComic search response: %w", err)
	}
	items := make([]CatalogManga, 0)
	seen := make(map[string]struct{})
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		address := attribute(node, "href")
		if address == "" {
			return
		}
		absolute, resolveErr := siteURL(root.String(), address)
		if resolveErr != nil {
			return
		}
		parsed, parseErr := url.Parse(absolute)
		if parseErr != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || !sourceHostMatches("ocecomic", root.Hostname(), parsed.Hostname()) || !isOceComicSeriesPath(parsed.Path) {
			return
		}
		parsed.RawQuery = ""
		parsed.Fragment = ""
		canonicalURL := parsed.String()
		if _, duplicate := seen[canonicalURL]; duplicate {
			return
		}
		title := strings.TrimSpace(cleanText(node))
		if title == "" {
			title = strings.TrimSpace(attribute(node, "title"))
		}
		if title == "" {
			if image := descendant(node, func(child *html.Node) bool {
				return child.Type == html.ElementNode && child.DataAtom == atom.Img
			}); image != nil {
				title = strings.TrimSpace(attribute(image, "alt"))
			}
		}
		if title == "" {
			return
		}
		seen[canonicalURL] = struct{}{}
		items = append(items, CatalogManga{ID: canonicalURL, Title: title, URL: canonicalURL})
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

func ocecomicChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	address, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	seriesURL, err := url.Parse(address)
	if err != nil || !sourceHostMatches("ocecomic", baseURL.Hostname(), seriesURL.Hostname()) {
		return nil, fmt.Errorf("OceComic manga URL uses an unexpected host")
	}
	seriesID, err := ocecomicSeriesID(seriesURL.Path)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, address, strings.TrimRight(base, "/")+"/")
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasClass(node, "issue-link") {
			return
		}
		issueURL, resolveErr := siteURL(address, attribute(node, "href"))
		if resolveErr != nil {
			return
		}
		parsed, parseErr := url.Parse(issueURL)
		if parseErr != nil || !sourceHostMatches("ocecomic", baseURL.Hostname(), parsed.Hostname()) || !ocecomicIssuePath(parsed.Path, seriesID) {
			return
		}
		parsed.RawQuery = ""
		parsed.Fragment = ""
		title := strings.TrimSpace(cleanText(node))
		if title == "" {
			return
		}
		chapters = append(chapters, Chapter{ID: parsed.String(), Title: title, Language: "en"})
	})
	sort.SliceStable(chapters, func(i, j int) bool {
		if comparison := model.CompareChapterTitles(chapters[i].Title, chapters[j].Title); comparison != 0 {
			return comparison < 0
		}
		return chapters[i].ID < chapters[j].ID
	})
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return uniqueChapters(chapters), nil
}

func ocecomicPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	baseURL, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	parsedChapter, err := url.Parse(chapterURL)
	if err != nil || !sourceHostMatches("ocecomic", baseURL.Hostname(), parsedChapter.Hostname()) {
		return nil, fmt.Errorf("OceComic chapter URL uses an unexpected host")
	}
	parsedChapter.Fragment = ""
	parsedChapter.RawQuery = ""
	chapterURL = parsedChapter.String()
	doc, err := fetchHTML(ctx, client, chapterURL, strings.TrimRight(base, "/")+"/")
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Img || !hasAncestorID(node, "Comic") || !hasAncestorClass(node, "page") {
			return
		}
		address := firstAttribute(node, "data-src", "data-original", "data-lazy-src", "src")
		if !isUsablePageSource(address) {
			return
		}
		absolute, resolveErr := siteURL(chapterURL, address)
		if resolveErr != nil {
			return
		}
		pages = append(pages, Page{URL: absolute, Referer: chapterURL})
	})
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("OceComic returned no chapter page images")
	}
	return pages, nil
}

func isOceComicSeriesPath(path string) bool {
	_, err := ocecomicSeriesID(path)
	return err == nil
}

func ocecomicSeriesID(path string) (string, error) {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) != 3 || !strings.EqualFold(segments[0], "comic") || !decimalDigits(segments[1]) || segments[2] == "" || decimalDigits(segments[2]) {
		return "", fmt.Errorf("invalid OceComic series path %q", path)
	}
	return segments[1], nil
}

func ocecomicIssuePath(path, seriesID string) bool {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	return len(segments) == 3 && strings.EqualFold(segments[0], "comic") && segments[1] == seriesID && decimalDigits(segments[2])
}

func decimalDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}
