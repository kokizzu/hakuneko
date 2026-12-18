package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
)

const yskComicsMaxChapterPages = 1000

var (
	yskComicSlugPattern      = regexp.MustCompile(`^[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*$`)
	yskIssueNamePattern      = regexp.MustCompile(`(?i)^(.+?)\s+([0-9]+(?:\.[0-9]+)?)#\s*$`)
	yskYearSuffixPattern     = regexp.MustCompile(`\s*\((?:19|20)[0-9]{2}\)$`)
	yskSlugYearSuffixPattern = regexp.MustCompile(`(?i)^(.+)-((?:19|20)[0-9]{2})$`)
)

type yskComicsConnector struct {
	siteBase string
	apiBase  string
	cdnHost  string
}

func (yskComicsConnector) ID() string { return "yskcomics" }

func (c yskComicsConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	slug, err := yskMangaSlug(bookmark.MangaID, c.siteBase)
	if err != nil {
		return nil, err
	}

	comicURL, err := yskAPIURL(c.apiBase, "comics", slug)
	if err != nil {
		return nil, err
	}
	var comicResponse yskComicResponse[yskComicDetail]
	if err := fetchJSON(ctx, client, comicURL, strings.TrimRight(c.siteBase, "/")+"/", &comicResponse); err != nil {
		return nil, fmt.Errorf("YSK Comics title metadata: %w", err)
	}
	if !comicResponse.Status {
		return nil, yskResponseError("YSK Comics title metadata", comicResponse.Message)
	}
	if language := strings.ToLower(strings.TrimSpace(comicResponse.Data.LanguageCode)); language != "en" {
		return nil, fmt.Errorf("YSK Comics title language is %q; only English titles are supported", language)
	}
	title := strings.TrimSpace(comicResponse.Data.FullName)
	if title == "" {
		return nil, errors.New("YSK Comics title metadata is missing the series title")
	}
	tags := make([]string, 0, len(comicResponse.Data.Genres))
	for _, genre := range comicResponse.Data.Genres {
		if genreName := strings.TrimSpace(genre.Name); genreName != "" {
			tags = append(tags, genreName)
		}
	}

	chapterListURL, err := yskAPIURL(c.apiBase, "comics", slug, "chapters")
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	seen := make(map[string]struct{})
	totalPages := 1
	for pageNumber := 1; pageNumber <= totalPages; pageNumber++ {
		address, err := url.Parse(chapterListURL)
		if err != nil {
			return nil, err
		}
		query := address.Query()
		query.Set("page", fmt.Sprint(pageNumber))
		address.RawQuery = query.Encode()

		var response yskComicResponse[yskChapterListPage]
		if err := fetchJSON(ctx, client, address.String(), strings.TrimRight(c.siteBase, "/")+"/", &response); err != nil {
			return nil, fmt.Errorf("YSK Comics chapter list page %d: %w", pageNumber, err)
		}
		if !response.Status {
			return nil, yskResponseError(fmt.Sprintf("YSK Comics chapter list page %d", pageNumber), response.Message)
		}
		meta := response.Data.Meta
		if meta.CurrentPage != 0 && meta.CurrentPage != pageNumber {
			return nil, fmt.Errorf("YSK Comics chapter list returned page %d while requesting page %d", meta.CurrentPage, pageNumber)
		}
		if pageNumber == 1 {
			totalPages = yskPaginationPageCount(meta)
			if totalPages > yskComicsMaxChapterPages {
				return nil, fmt.Errorf("YSK Comics chapter list has too many pages: %d", totalPages)
			}
		}
		if len(response.Data.Chapters) == 0 && pageNumber < totalPages {
			return nil, fmt.Errorf("YSK Comics chapter list page %d was empty before the final page", pageNumber)
		}
		for _, entry := range response.Data.Chapters {
			chapterSlug := strings.TrimSpace(entry.Slug)
			if !yskComicSlugPattern.MatchString(chapterSlug) {
				return nil, fmt.Errorf("YSK Comics returned an invalid chapter slug %q", chapterSlug)
			}
			if _, duplicate := seen[chapterSlug]; duplicate {
				continue
			}
			chapterName := yskChapterTitle(entry.Name)
			if chapterName == "" {
				return nil, fmt.Errorf("YSK Comics chapter %q has no title", chapterSlug)
			}
			seen[chapterSlug] = struct{}{}
			chapters = append(chapters, Chapter{
				ID:         strings.TrimRight(c.siteBase, "/") + "/en/chapter/" + chapterSlug,
				Title:      chapterName,
				Language:   "en",
				MangaTitle: title,
				MangaTags:  append([]string(nil), tags...),
			})
		}
	}
	if len(chapters) == 0 {
		return nil, errors.New("YSK Comics did not return any chapters")
	}
	return chapters, nil
}

func (c yskComicsConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	slug, err := yskChapterSlug(chapter.ID, c.siteBase)
	if err != nil {
		return nil, err
	}
	address, err := yskAPIURL(c.apiBase, "chapters", slug, "images")
	if err != nil {
		return nil, err
	}
	var response yskComicResponse[[]string]
	if err := fetchJSON(ctx, client, address, chapter.ID, &response); err != nil {
		return nil, fmt.Errorf("YSK Comics images: %w", err)
	}
	if !response.Status {
		return nil, yskResponseError("YSK Comics images", response.Message)
	}
	if len(response.Data) == 0 {
		return nil, errors.New("YSK Comics returned no page images")
	}

	cdnHost := strings.TrimSpace(c.cdnHost)
	if cdnHost == "" {
		cdnHost = "cdn.ysk-comics.com"
	}
	pages := make([]Page, 0, len(response.Data))
	for _, raw := range response.Data {
		imageURL, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || imageURL.Hostname() == "" || !strings.EqualFold(imageURL.Hostname(), cdnHost) {
			return nil, fmt.Errorf("YSK Comics returned an invalid image URL %q", raw)
		}
		if imageURL.Scheme != "https" {
			if !(imageURL.Scheme == "http" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.siteBase)), "http://")) {
				return nil, fmt.Errorf("YSK Comics returned a non-HTTPS image URL %q", raw)
			}
		}
		pages = append(pages, Page{URL: imageURL.String(), Referer: chapter.ID})
	}
	return uniquePages(pages), nil
}

type yskComicResponse[T any] struct {
	Status  bool   `json:"status"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type yskComicDetail struct {
	FullName     string `json:"full_name"`
	LanguageCode string `json:"language_code"`
	Genres       []struct {
		Name string `json:"name"`
	} `json:"genres"`
}

type yskChapterListPage struct {
	Chapters []yskChapterEntry `json:"data_messages"`
	Meta     yskPaginationMeta `json:"meta"`
}

type yskPaginationMeta struct {
	Total       int `json:"total"`
	PerPage     int `json:"per_page"`
	CurrentPage int `json:"current_page"`
	TotalPages  int `json:"total_pages"`
}

type yskChapterEntry struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func yskAPIURL(base string, segments ...string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("YSK Comics API URL is invalid")
	}
	for _, segment := range segments {
		if segment == "" || strings.ContainsAny(segment, "/?#") {
			return "", errors.New("YSK Comics API path contains an invalid segment")
		}
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/" + strings.Join(segments, "/")
	parsed.RawPath = ""
	parsed.RawQuery = ""
	return parsed.String(), nil
}

func yskMangaSlug(raw, siteBase string) (string, error) {
	return yskURLSlug(raw, siteBase, "comic")
}

func yskTitleFromSlug(slug string) string {
	slug = strings.TrimSpace(slug)
	match := yskSlugYearSuffixPattern.FindStringSubmatch(slug)
	if len(match) == 3 {
		return strings.ReplaceAll(match[1], "-", " ") + " (" + match[2] + ")"
	}
	return strings.ReplaceAll(slug, "-", " ")
}

func yskChapterSlug(raw, siteBase string) (string, error) {
	return yskURLSlug(raw, siteBase, "chapter")
}

func yskURLSlug(raw, siteBase, pageType string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("YSK Comics %s URL is invalid", pageType)
	}
	base, err := url.Parse(strings.TrimSpace(siteBase))
	if err != nil || base.Hostname() == "" || normalizeSourceHost(parsed.Hostname()) != normalizeSourceHost(base.Hostname()) {
		return "", fmt.Errorf("YSK Comics %s URL is not on the configured source host", pageType)
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 3 || parts[0] != "en" || parts[1] != pageType || !yskComicSlugPattern.MatchString(parts[2]) {
		return "", fmt.Errorf("YSK Comics URL must use the /en/%s/<slug> path", pageType)
	}
	return parts[2], nil
}

func yskPaginationPageCount(meta yskPaginationMeta) int {
	if meta.TotalPages > 0 {
		return meta.TotalPages
	}
	if meta.Total > 0 && meta.PerPage > 0 {
		return (meta.Total + meta.PerPage - 1) / meta.PerPage
	}
	return 1
}

func yskChapterTitle(name string) string {
	name = strings.TrimSpace(name)
	match := yskIssueNamePattern.FindStringSubmatch(name)
	if len(match) != 3 {
		return name
	}
	series := strings.TrimSpace(yskYearSuffixPattern.ReplaceAllString(strings.TrimSpace(match[1]), ""))
	if series == "" {
		return name
	}
	return fmt.Sprintf("%s Issue #%s", series, match[2])
}

func yskResponseError(operation, message string) error {
	message = strings.TrimSpace(message)
	if message == "" {
		message = "unsuccessful API response"
	}
	return fmt.Errorf("%s: %s", operation, message)
}
