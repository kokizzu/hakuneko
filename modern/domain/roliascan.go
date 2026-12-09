package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
)

const roliaScanChapterPageSize = 500

type roliaScanChapterList struct {
	Success  bool               `json:"success"`
	HasMore  bool               `json:"has_more"`
	Message  string             `json:"message"`
	Chapters []roliaScanChapter `json:"chapters"`
}

type roliaScanChapter struct {
	ID       string `json:"id"`
	Number   string `json:"chapter"`
	Title    string `json:"title"`
	Language string `json:"language"`
	URL      string `json:"url"`
}

type roliaScanChapterContent struct {
	Success     bool     `json:"success"`
	Message     string   `json:"message"`
	ChapterType string   `json:"chapter_type"`
	Images      []string `json:"images"`
}

type roliaScanSearchRequest struct {
	Query string `json:"query"`
	Limit int    `json:"limit"`
}

type roliaScanSearchResponse struct {
	Success bool                 `json:"success"`
	Message string               `json:"message"`
	Results []roliaScanSearchHit `json:"results"`
}

type roliaScanSearchHit struct {
	ID        json.RawMessage `json:"id"`
	Title     string          `json:"title"`
	Slug      string          `json:"slug"`
	Permalink string          `json:"permalink"`
}

func roliaScanChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	parsedMangaURL, err := url.Parse(mangaURL)
	if err != nil {
		return nil, err
	}
	mangaPath, ok := roliaScanMangaPath(parsedMangaURL.Path)
	if !ok {
		return nil, fmt.Errorf("RoliaScan URL %q is not a manga page", mangaURL)
	}
	parsedMangaURL.Path = mangaPath
	parsedMangaURL.RawPath = ""
	mangaURL = parsedMangaURL.String()

	doc, err := fetchHTML(ctx, client, mangaURL, base)
	if err != nil {
		return nil, err
	}
	mangaID := ""
	walk(doc, func(node *html.Node) {
		if mangaID == "" && node.Type == html.ElementNode {
			mangaID = attribute(node, "data-manga-id")
		}
	})
	if mangaID == "" {
		return nil, errors.New("RoliaScan manga page did not include its numeric manga ID")
	}
	if _, err := strconv.ParseUint(mangaID, 10, 64); err != nil {
		return nil, fmt.Errorf("RoliaScan manga page returned an invalid manga ID %q", mangaID)
	}

	chapters := make([]Chapter, 0)
	for offset, page := 0, 0; ; page++ {
		if page >= 100 {
			return nil, errors.New("RoliaScan chapter list exceeded 100 pages")
		}
		requestURL, err := roliaScanAPIURL(base, "/auth/manga-chapters")
		if err != nil {
			return nil, err
		}
		query := requestURL.Query()
		query.Set("manga_id", mangaID)
		query.Set("offset", strconv.Itoa(offset))
		query.Set("limit", strconv.Itoa(roliaScanChapterPageSize))
		query.Set("order", "ASC")
		requestURL.RawQuery = query.Encode()

		var response roliaScanChapterList
		if err := fetchJSON(ctx, client, requestURL.String(), mangaURL, &response); err != nil {
			return nil, err
		}
		if !response.Success {
			return nil, roliaScanResponseError("chapter list", response.Message)
		}
		for _, item := range response.Chapters {
			chapterURL, err := roliaScanChapterURL(base, mangaURL, item)
			if err != nil {
				return nil, err
			}
			number := strings.TrimSpace(item.Number)
			title := strings.TrimSpace(item.Title)
			if number != "" && !strings.EqualFold(number, "N/A") {
				title = "Chapter " + number
			}
			if title == "" || strings.EqualFold(title, "N/A") {
				continue
			}
			language := strings.ToLower(strings.TrimSpace(item.Language))
			if language == "" {
				language = "en"
			}
			chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: language})
		}
		if !response.HasMore {
			break
		}
		if len(response.Chapters) == 0 {
			return nil, errors.New("RoliaScan chapter list claimed more results without returning any")
		}
		offset += len(response.Chapters)
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("RoliaScan manga has no available chapters")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func roliaScanPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	chapterID, err := roliaScanChapterID(chapterURL)
	if err != nil {
		return nil, err
	}
	requestURL, err := roliaScanAPIURL(chapterURL, "/auth/chapter-content")
	if err != nil {
		return nil, err
	}
	query := requestURL.Query()
	query.Set("chapter_id", chapterID)
	requestURL.RawQuery = query.Encode()

	var response roliaScanChapterContent
	if err := fetchJSON(ctx, client, requestURL.String(), chapterURL, &response); err != nil {
		return nil, err
	}
	if !response.Success {
		return nil, roliaScanResponseError("chapter content", response.Message)
	}
	if response.ChapterType != "media" {
		return nil, fmt.Errorf("RoliaScan chapter %s uses unsupported content type %q", chapterID, response.ChapterType)
	}
	if len(response.Images) == 0 {
		return nil, fmt.Errorf("RoliaScan chapter %s returned no page images", chapterID)
	}

	pages := make([]Page, 0, len(response.Images))
	for _, address := range response.Images {
		imageURL, err := roliaScanImageURL(address)
		if err != nil {
			return nil, err
		}
		pages = append(pages, Page{URL: imageURL, Referer: chapterURL})
	}
	return uniquePages(pages), nil
}

func roliaScanSearchManga(ctx context.Context, client *http.Client, base, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	endpoint, err := roliaScanAPIURL(base, "/auth/search")
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(roliaScanSearchRequest{Query: query, Limit: 20})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
	request.Header.Set("Accept", "application/json,*/*")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Referer", strings.TrimRight(base, "/")+"/")
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request RoliaScan catalog: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("RoliaScan catalog returned HTTP %d", response.StatusCode)
	}
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 24<<20))
	if err != nil {
		return nil, err
	}
	if len(responseBody) >= 24<<20 {
		return nil, errors.New("RoliaScan catalog response exceeded 24 MiB")
	}
	var result roliaScanSearchResponse
	if err := decodeJSONResponse(endpoint.String(), responseBody, &result); err != nil {
		return nil, err
	}
	if !result.Success {
		return nil, roliaScanResponseError("catalog search", result.Message)
	}

	items := make([]CatalogManga, 0, len(result.Results))
	seen := make(map[string]struct{}, len(result.Results))
	for _, hit := range result.Results {
		id := strings.Trim(strings.TrimSpace(string(hit.ID)), `"`)
		if _, err := strconv.ParseUint(id, 10, 64); err != nil {
			continue
		}
		title := strings.TrimSpace(hit.Title)
		if title == "" {
			continue
		}
		mangaURL, err := roliaScanSearchResultURL(base, hit.Permalink, hit.Slug)
		if err != nil {
			return nil, err
		}
		if _, duplicate := seen[mangaURL]; duplicate {
			continue
		}
		seen[mangaURL] = struct{}{}
		items = append(items, CatalogManga{ID: id, Title: title, URL: mangaURL})
	}
	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
	})
	return items, nil
}

func roliaScanSearchResultURL(base, permalink, slug string) (string, error) {
	root, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	var result *url.URL
	if strings.TrimSpace(permalink) != "" {
		result, err = url.Parse(strings.TrimSpace(permalink))
		if err != nil {
			return "", err
		}
		result = root.ResolveReference(result)
		if !sourceHostMatches("roliascan", root.Hostname(), result.Hostname()) {
			return "", fmt.Errorf("RoliaScan catalog result uses unexpected host %q", result.Hostname())
		}
		if _, ok := roliaScanMangaPath(result.Path); !ok {
			return "", fmt.Errorf("RoliaScan catalog result has unexpected path %q", result.Path)
		}
	} else {
		slug = strings.TrimSpace(slug)
		if slug == "" || strings.ContainsAny(slug, "/\\") || slug == "." || slug == ".." {
			return "", errors.New("RoliaScan catalog result has no valid manga slug")
		}
		result = root.ResolveReference(&url.URL{Path: "/manga/" + url.PathEscape(slug)})
	}
	result.Scheme = root.Scheme
	result.Host = root.Host
	result.Path = strings.TrimRight(result.Path, "/") + "/"
	result.RawPath = ""
	result.RawQuery = ""
	result.Fragment = ""
	return result.String(), nil
}

func roliaScanChapterURL(base, mangaURL string, item roliaScanChapter) (string, error) {
	if strings.TrimSpace(item.URL) == "" {
		return "", fmt.Errorf("RoliaScan chapter %q has no URL", item.ID)
	}
	address, err := url.Parse(strings.TrimSpace(item.URL))
	if err != nil {
		return "", err
	}
	root, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	address = root.ResolveReference(address)
	if !sourceHostMatches("roliascan", root.Hostname(), address.Hostname()) {
		return "", fmt.Errorf("RoliaScan chapter uses unexpected host %q", address.Hostname())
	}
	chapterID, err := roliaScanChapterID(address.String())
	if err != nil {
		return "", err
	}
	if item.ID != "" && item.ID != chapterID {
		return "", fmt.Errorf("RoliaScan chapter URL ID %q does not match API ID %q", chapterID, item.ID)
	}
	series, err := url.Parse(mangaURL)
	if err != nil {
		return "", err
	}
	seriesPath, ok := roliaScanMangaPath(series.Path)
	if !ok {
		return "", fmt.Errorf("invalid RoliaScan manga path %q", series.Path)
	}
	seriesParts := strings.Split(strings.Trim(seriesPath, "/"), "/")
	chapterParts := strings.Split(strings.Trim(address.Path, "/"), "/")
	if len(seriesParts) != 2 || len(chapterParts) != 3 || chapterParts[1] != seriesParts[1] {
		return "", fmt.Errorf("RoliaScan chapter path %q does not match manga %q", address.Path, series.Path)
	}
	address.Scheme = root.Scheme
	address.Host = root.Host
	address.RawQuery = ""
	address.Fragment = ""
	address.Path = strings.TrimRight(address.Path, "/") + "/"
	address.RawPath = ""
	return address.String(), nil
}

func roliaScanChapterID(chapterURL string) (string, error) {
	parsed, err := url.Parse(chapterURL)
	if err != nil {
		return "", fmt.Errorf("invalid RoliaScan chapter URL: %w", err)
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 3 || parts[0] != "read" {
		return "", fmt.Errorf("invalid RoliaScan chapter path %q", parsed.Path)
	}
	lastHyphen := strings.LastIndex(parts[2], "-")
	if lastHyphen <= 0 || !strings.HasPrefix(parts[2], "ch") {
		return "", fmt.Errorf("invalid RoliaScan chapter ID in %q", parsed.Path)
	}
	id := parts[2][lastHyphen+1:]
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return "", fmt.Errorf("invalid RoliaScan chapter ID in %q", parsed.Path)
	}
	return id, nil
}

func roliaScanMangaPath(rawPath string) (string, bool) {
	parts := strings.Split(strings.Trim(rawPath, "/"), "/")
	if len(parts) == 2 && parts[0] == "manga" && validRoliaScanSlug(parts[1]) {
		return "/manga/" + url.PathEscape(parts[1]) + "/", true
	}
	if len(parts) == 3 && parts[0] == "read" && validRoliaScanSlug(parts[1]) {
		if _, err := roliaScanChapterID("https://roliascan.com/" + strings.Join(parts, "/")); err == nil {
			return "/manga/" + url.PathEscape(parts[1]) + "/", true
		}
	}
	return "", false
}

func validRoliaScanSlug(slug string) bool {
	return slug != "" && slug != "." && slug != ".." && !strings.ContainsAny(slug, "/\\")
}

func roliaScanImageURL(address string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return "", err
	}
	if !parsed.IsAbs() {
		cdn, _ := url.Parse("https://roliascan.org/")
		parsed = cdn.ResolveReference(parsed)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", fmt.Errorf("RoliaScan image uses unsupported URL scheme %q", parsed.Scheme)
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "roliascan.org" && !strings.HasSuffix(host, ".roliascan.org") {
		return "", fmt.Errorf("RoliaScan image uses unexpected host %q", parsed.Hostname())
	}
	if parsed.User != nil || parsed.Path == "" || (parsed.Port() != "" && parsed.Port() != "443") {
		return "", errors.New("RoliaScan image URL is invalid")
	}
	parsed.Scheme = "https"
	return parsed.String(), nil
}

func roliaScanAPIURL(base, endpoint string) (*url.URL, error) {
	root, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	return root.ResolveReference(&url.URL{Path: path.Clean("/" + endpoint)}), nil
}

func roliaScanResponseError(label, message string) error {
	message = strings.TrimSpace(message)
	if message == "" {
		message = "upstream returned success=false"
	}
	return fmt.Errorf("RoliaScan %s: %s", label, message)
}
