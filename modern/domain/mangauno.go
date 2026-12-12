package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
)

type mangaUnoConnector struct {
	base string
}

func (mangaUnoConnector) ID() string { return "mangauno" }

type mangaUnoSearchResponse struct {
	Data []struct {
		Slug         string `json:"slug"`
		Title        string `json:"title"`
		EnglishTitle string `json:"english_title"`
	} `json:"data"`
}

func (c mangaUnoConnector) SearchManga(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	baseURL, err := url.Parse(strings.TrimRight(c.base, "/"))
	if err != nil {
		return nil, err
	}
	searchURL := *baseURL
	searchURL.Path = "/search"
	searchParams := searchURL.Query()
	searchParams.Set("title", query)
	searchURL.RawQuery = searchParams.Encode()

	apiURL := *baseURL
	apiURL.Path = "/api/search/advanced"
	apiParams := apiURL.Query()
	apiParams.Set("title", query)
	apiParams.Set("limit", "24")
	apiURL.RawQuery = apiParams.Encode()

	var response mangaUnoSearchResponse
	if err := fetchMangaUnoJSON(ctx, client, c.base, apiURL.String(), searchURL.String(), &response); err != nil {
		return nil, fmt.Errorf("MangaUno catalog search: %w", err)
	}
	items := make([]CatalogManga, 0, len(response.Data))
	seen := make(map[string]struct{}, len(response.Data))
	for _, result := range response.Data {
		slug := strings.TrimSpace(result.Slug)
		if !mangaUnoSlugPattern.MatchString(slug) {
			continue
		}
		key := strings.ToLower(slug)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		title := strings.TrimSpace(result.EnglishTitle)
		if title == "" {
			title = strings.TrimSpace(result.Title)
		}
		if title == "" {
			continue
		}
		seen[key] = struct{}{}
		items = append(items, CatalogManga{
			ID:    slug,
			Title: title,
			URL:   strings.TrimRight(c.base, "/") + "/m/" + url.PathEscape(slug),
		})
	}
	return items, nil
}

type mangaUnoMangaResponse struct {
	Manga struct {
		EnglishTitle string `json:"english_title"`
		Title        string `json:"title"`
		Genres       string `json:"genres"`
		Tags         string `json:"tags"`
	} `json:"manga"`
	Chapters []mangaUnoChapter `json:"chapters"`
}

type mangaUnoChapter struct {
	ID        int64  `json:"id"`
	Number    string `json:"chapter_number"`
	Title     string `json:"title"`
	Language  string `json:"language"`
	PageCount int    `json:"page_count"`
}

type mangaUnoChapterResponse struct {
	Pages      []string `json:"pages"`
	PagesSaver []string `json:"pages_saver"`
}

func (c mangaUnoConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	slug, err := mangaUnoSlug(bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	titleURL := strings.TrimRight(c.base, "/") + "/m/" + url.PathEscape(slug)
	apiURL := strings.TrimRight(c.base, "/") + "/api/manga/" + url.PathEscape(slug)
	var response mangaUnoMangaResponse
	if err := fetchMangaUnoJSON(ctx, client, c.base, apiURL, titleURL, &response); err != nil {
		return nil, fmt.Errorf("MangaUno manga catalog: %w", err)
	}
	mangaTitle := strings.TrimSpace(response.Manga.EnglishTitle)
	if mangaTitle == "" {
		mangaTitle = strings.TrimSpace(response.Manga.Title)
	}
	if mangaTitle == "" {
		mangaTitle = bookmark.Title
	}
	chapters := make([]Chapter, 0, len(response.Chapters))
	for _, item := range response.Chapters {
		if item.ID <= 0 {
			continue
		}
		language := normalizeLanguage(item.Language)
		if language != "en" && language != "id" {
			continue
		}
		number := mangaUnoChapterNumber(item.Number)
		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = "Chapter " + number
		}
		chapters = append(chapters, Chapter{
			ID:         mangaUnoChapterID(slug, item.ID),
			Title:      title,
			Language:   language,
			MangaTitle: mangaTitle,
		})
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("MangaUno returned no chapters")
	}
	attachMangaMetadata(chapters, mangaTitle, mangaUnoTags(response.Manga.Genres, response.Manga.Tags))
	return chapters, nil
}

func (c mangaUnoConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	slug, chapterID, err := parseMangaUnoChapterID(chapter.ID)
	if err != nil {
		return nil, err
	}
	chapterURL := strings.TrimRight(c.base, "/") + "/r/" + url.PathEscape(slug) + "/" + chapterID
	apiURL := strings.TrimRight(c.base, "/") + "/api/chapter/" + chapterID
	var response mangaUnoChapterResponse
	if err := fetchMangaUnoJSON(ctx, client, c.base, apiURL, chapterURL, &response); err != nil {
		return nil, fmt.Errorf("MangaUno chapter pages: %w", err)
	}
	images := response.Pages
	if len(images) == 0 {
		images = response.PagesSaver
	}
	if len(images) == 0 {
		return nil, errors.New("MangaUno chapter returned no page images")
	}
	pages := make([]Page, 0, len(images))
	seen := make(map[string]struct{}, len(images))
	for _, image := range images {
		parsed, err := url.Parse(strings.TrimSpace(image))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
			continue
		}
		if _, duplicate := seen[parsed.String()]; duplicate {
			continue
		}
		seen[parsed.String()] = struct{}{}
		pages = append(pages, Page{URL: parsed.String(), Referer: chapterURL})
	}
	if len(pages) == 0 {
		return nil, errors.New("MangaUno chapter returned no usable page URLs")
	}
	return pages, nil
}

func mangaUnoSlug(mangaID string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(mangaID))
	if err != nil {
		return "", errors.New("MangaUno manga URL is invalid")
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 2 || segments[0] != "m" || !mangaUnoSlugPattern.MatchString(segments[1]) {
		return "", errors.New("MangaUno manga URL must use /m/{slug}")
	}
	return segments[1], nil
}

var mangaUnoSlugPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*$`)

func mangaUnoChapterID(slug string, id int64) string {
	return "mangauno:" + slug + ":" + fmt.Sprint(id)
}

func parseMangaUnoChapterID(value string) (slug, id string, err error) {
	parts := strings.Split(value, ":")
	if len(parts) != 3 || parts[0] != "mangauno" || !mangaUnoSlugPattern.MatchString(parts[1]) || !mangaUnoIDPattern.MatchString(parts[2]) {
		return "", "", errors.New("MangaUno chapter ID is invalid")
	}
	return parts[1], parts[2], nil
}

var mangaUnoIDPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

func mangaUnoChapterNumber(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parts := strings.SplitN(value, ".", 2)
	integer := strings.TrimLeft(parts[0], "0")
	if integer == "" {
		integer = "0"
	}
	if len(parts) == 1 {
		return integer
	}
	fraction := strings.TrimRight(parts[1], "0")
	if fraction == "" {
		return integer
	}
	return integer + "." + fraction
}

func mangaUnoTags(values ...string) []string {
	var tags []string
	for _, value := range values {
		var decoded []string
		if json.Unmarshal([]byte(value), &decoded) == nil {
			for _, tag := range decoded {
				if tag = strings.TrimSpace(tag); tag != "" {
					tags = append(tags, tag)
				}
			}
		}
	}
	return mergeTags(nil, tags)
}

func fetchMangaUnoJSON(ctx context.Context, client *http.Client, base, address, referer string, result any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
	request.Header.Set("Accept", "application/json, text/plain, */*")
	request.Header.Set("Origin", strings.TrimRight(base, "/"))
	request.Header.Set("Referer", referer)
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("request %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("request %s returned HTTP %d", request.URL.Host, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 24<<20+1))
	if err != nil {
		return err
	}
	if len(body) > 24<<20 {
		return fmt.Errorf("response from %s exceeded 24 MiB", request.URL.Host)
	}
	return decodeJSONResponse(request.URL.Host, body, result)
}

type chapterAugmentRoute struct {
	connectorID    string
	mangaID        string
	chapterNumbers map[string]struct{}
}

func augmentChapterList(ctx context.Context, client *http.Client, bookmark model.Bookmark, chapters []Chapter, providers map[string]Connector, routes map[string]chapterAugmentRoute) ([]Chapter, error) {
	route, ok := routes[bookmark.MangaID]
	if !ok {
		return chapters, nil
	}
	provider, ok := providers[route.connectorID]
	if !ok {
		return nil, fmt.Errorf("chapter augmentation connector %q is not registered", route.connectorID)
	}
	providerBookmark := bookmark
	providerBookmark.Connector = route.connectorID
	providerBookmark.MangaID = route.mangaID
	extra, err := provider.ListChapters(ctx, client, providerBookmark)
	if err != nil {
		return nil, fmt.Errorf("%s chapter augmentation: %w", route.connectorID, err)
	}
	seen := make(map[string]struct{}, len(chapters))
	seenNumbers := make(map[string]struct{}, len(chapters))
	for _, chapter := range chapters {
		seen[ChapterTitleKey(chapter.Title, chapter.Language)] = struct{}{}
		if normalizeLanguage(chapter.Language) == "en" {
			if number, found := chapterNumberFromTitle(chapter.Title); found {
				seenNumbers[number] = struct{}{}
			}
		}
	}
	for _, chapter := range extra {
		if normalizeLanguage(chapter.Language) != "en" {
			continue
		}
		number, ok := mangaUnoNumberFromTitle(chapter.Title)
		if !ok {
			continue
		}
		if _, wanted := route.chapterNumbers[number]; !wanted {
			continue
		}
		if _, exists := seenNumbers[number]; exists {
			continue
		}
		chapter.Title = "Ch." + number
		chapter.Language = "en"
		chapter.ID = encodeFallbackChapterID(route.connectorID, chapter.ID)
		key := ChapterTitleKey(chapter.Title, chapter.Language)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		seenNumbers[number] = struct{}{}
		chapters = append(chapters, chapter)
	}
	return uniqueChapters(chapters), nil
}

var mangaUnoNumberInTitle = regexp.MustCompile(`(?i)\b(?:chapter|ch\.?)\s*([0-9]+(?:\.[0-9]+)?)\b`)

func mangaUnoNumberFromTitle(title string) (string, bool) {
	return chapterNumberFromTitle(title)
}

func chapterNumberFromTitle(title string) (string, bool) {
	match := mangaUnoNumberInTitle.FindStringSubmatch(title)
	if len(match) != 2 {
		return "", false
	}
	return mangaUnoChapterNumber(match[1]), true
}
