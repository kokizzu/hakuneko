package domain

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	comicEaselPageSize      = 100
	comicEaselLonerLifeSlug = "hitoribocchi-no-isekai-kouryaku"
)

var (
	comicEaselChapterSlugPattern  = regexp.MustCompile(`(?i)^(.+)-chapter-(\d+(?:-\d+)*)$`)
	comicEaselChapterTitlePattern = regexp.MustCompile(`(?i)\bchapter\s+(\d+(?:\.\d+)?)\b`)
)

type comicEaselPost struct {
	Slug  string `json:"slug"`
	Link  string `json:"link"`
	Title struct {
		Rendered string `json:"rendered"`
	} `json:"title"`
}

func comicEaselSeriesSlug(mangaPath string) (string, bool) {
	base := path.Base(strings.TrimRight(mangaPath, "/"))
	match := comicEaselChapterSlugPattern.FindStringSubmatch(base)
	if len(match) != 3 {
		return "", false
	}
	return strings.ToLower(match[1]), true
}

func comicEaselChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	parsed, err := url.Parse(bookmark.MangaID)
	if err != nil {
		return nil, fmt.Errorf("parse Comic Easel title URL: %w", err)
	}
	seriesSlug, ok := comicEaselSeriesSlug(parsed.Path)
	if !ok {
		return nil, fmt.Errorf("Comic Easel title URL does not identify a chapter: %s", parsed.Path)
	}
	endpoint, err := url.Parse(strings.TrimRight(base, "/") + "/wp-json/wp/v2/comic")
	if err != nil {
		return nil, err
	}
	query := endpoint.Query()
	query.Set("search", strings.ReplaceAll(seriesSlug, "-", " "))
	query.Set("per_page", strconv.Itoa(comicEaselPageSize))
	query.Set("_fields", "slug,link,title")
	chapters := make([]Chapter, 0)
	totalPages := 1
	for page := 1; page <= totalPages; page++ {
		query.Set("page", strconv.Itoa(page))
		endpoint.RawQuery = query.Encode()
		var posts []comicEaselPost
		pageCount, err := fetchComicEaselPosts(ctx, client, endpoint.String(), bookmark.MangaID, &posts)
		if err != nil {
			return nil, err
		}
		if pageCount > 0 {
			totalPages = pageCount
		} else if len(posts) < comicEaselPageSize {
			totalPages = page
		} else {
			totalPages = page + 1
		}
		for _, post := range posts {
			if !strings.HasPrefix(strings.ToLower(post.Slug), seriesSlug+"-chapter-") {
				continue
			}
			titleMatch := comicEaselChapterTitlePattern.FindStringSubmatch(html.UnescapeString(post.Title.Rendered))
			if len(titleMatch) != 2 {
				continue
			}
			chapterURL, err := url.Parse(post.Link)
			if err != nil || chapterURL.Scheme != "https" && chapterURL.Scheme != "http" {
				continue
			}
			baseURL, err := url.Parse(base)
			if err != nil || normalizeSourceHost(chapterURL.Hostname()) != normalizeSourceHost(baseURL.Hostname()) {
				continue
			}
			chapters = append(chapters, Chapter{
				ID:         chapterURL.String(),
				Title:      "Chapter " + titleMatch[1],
				Language:   "en",
				MangaTitle: bookmark.Title,
			})
		}
	}
	sort.SliceStable(chapters, func(i, j int) bool {
		left, _ := strconv.ParseFloat(strings.TrimPrefix(chapters[i].Title, "Chapter "), 64)
		right, _ := strconv.ParseFloat(strings.TrimPrefix(chapters[j].Title, "Chapter "), 64)
		return left < right
	})
	if len(chapters) == 0 {
		return nil, fmt.Errorf("Comic Easel API returned no chapters for %s", seriesSlug)
	}
	return uniqueChapters(chapters), nil
}

func fetchComicEaselPosts(ctx context.Context, client *http.Client, address, referer string, posts *[]comicEaselPost) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
	request.Header.Set("Accept", "application/json,*/*")
	request.Header.Set("Referer", referer)
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, fmt.Errorf("request %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return 0, fmt.Errorf("Comic Easel chapter list returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 24<<20))
	if err != nil {
		return 0, err
	}
	if err := decodeJSONResponse(address, body, posts); err != nil {
		return 0, err
	}
	pageCount, _ := strconv.Atoi(response.Header.Get("X-WP-TotalPages"))
	return pageCount, nil
}

func comicEaselPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	return pagesFromHTML(ctx, client, chapterURL, chapterURL, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.DataAtom == atom.Img && hasAncestorClass(node, "entry-content")
	})
}
