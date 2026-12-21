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
)

type comizyConnector struct {
	base string
}

func (comizyConnector) ID() string { return "comizy" }

type comizyNextData struct {
	Props struct {
		PageProps struct {
			InitialManga   *comizyMangaData   `json:"initialManga"`
			InitialChapter *comizyChapterData `json:"initialChapter"`
		} `json:"pageProps"`
	} `json:"props"`
}

type comizyMangaData struct {
	Name     string               `json:"name"`
	Title    string               `json:"title"`
	Chapters []comizyChapterEntry `json:"chapters"`
}

type comizyChapterEntry struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
	URL  string `json:"url"`
}

type comizyChapterData struct {
	Pages []json.RawMessage `json:"pages"`
}

type comizyPageData struct {
	URL string `json:"url"`
	Src string `json:"src"`
}

var comizyPathPartPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*$`)

func (c comizyConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := comizySeriesURL(c.base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, c.base)
	if err != nil {
		return nil, err
	}
	var data comizyNextData
	if err := decodeComizyNextData(doc, &data); err != nil {
		return nil, err
	}
	manga := data.Props.PageProps.InitialManga
	if manga == nil || len(manga.Chapters) == 0 {
		return nil, errors.New("Comizy series page did not include chapter data")
	}
	title := strings.TrimSpace(manga.Name)
	if title == "" {
		title = strings.TrimSpace(manga.Title)
	}
	if title == "" {
		title = bookmark.Title
	}
	chapters := make([]Chapter, 0, len(manga.Chapters))
	for _, item := range manga.Chapters {
		chapterTitle := strings.TrimSpace(item.Name)
		if chapterTitle == "" {
			continue
		}
		chapterURL, err := comizyChapterURL(c.base, mangaURL, item.URL, item.Slug)
		if err != nil {
			continue
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: chapterTitle, Language: "en", MangaTitle: title})
	}
	if len(chapters) == 0 {
		return nil, errors.New("Comizy series page did not include usable chapter URLs")
	}
	return uniqueChapters(chapters), nil
}

func (c comizyConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	chapterURL, err := comizyChapterURL(c.base, "", chapter.ID, "")
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, chapterURL, c.base)
	if err != nil {
		return nil, err
	}
	var data comizyNextData
	if err := decodeComizyNextData(doc, &data); err != nil {
		return nil, err
	}
	chapterData := data.Props.PageProps.InitialChapter
	if chapterData == nil || len(chapterData.Pages) == 0 {
		return nil, errors.New("Comizy chapter page did not include page data")
	}
	pages := make([]Page, 0, len(chapterData.Pages))
	for _, raw := range chapterData.Pages {
		address, err := comizyPageAddress(raw)
		if err != nil || address == "" {
			continue
		}
		pageURL, err := comizyImageURL(c.base, chapterURL, address)
		if err != nil {
			continue
		}
		pages = append(pages, Page{URL: pageURL, Referer: chapterURL})
	}
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("Comizy chapter page did not include usable page images")
	}
	return pages, nil
}

func comizySeriesURL(base, address string) (string, error) {
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Hostname() == "" {
		return "", errors.New("Comizy base URL is invalid")
	}
	absolute, err := siteURL(base, address)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(absolute)
	if err != nil || !comizySameSite(baseURL, parsed) {
		return "", errors.New("Comizy manga URL is outside the registered source")
	}
	seriesPath, _, ok := comizySeriesPath(parsed.Path)
	if !ok {
		return "", errors.New("Comizy manga URL is not a series page")
	}
	parsed.Scheme = baseURL.Scheme
	parsed.Host = baseURL.Host
	parsed.Path = seriesPath
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func comizySeriesPath(pathValue string) (seriesPath, slug string, ok bool) {
	parts := strings.Split(strings.Trim(pathValue, "/"), "/")
	if len(parts) == 2 && comizyKnownChapterSlug(parts[1]) {
		if !comizyPathPartPattern.MatchString(parts[1]) {
			return "", "", false
		}
		parts = parts[:1]
	} else if len(parts) != 1 {
		return "", "", false
	}
	if len(parts) != 1 || !comizyPathPartPattern.MatchString(parts[0]) {
		return "", "", false
	}
	return "/" + parts[0], parts[0], true
}

func comizyKnownChapterSlug(value string) bool {
	slug := strings.ToLower(strings.Trim(value, "/"))
	return strings.HasPrefix(slug, "chapter-") ||
		strings.HasPrefix(slug, "extra-") ||
		(strings.HasPrefix(slug, "vol-") && strings.Contains(slug, "afterword"))
}

func comizyChapterURL(base, mangaURL, address, slug string) (string, error) {
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Hostname() == "" {
		return "", errors.New("Comizy base URL is invalid")
	}
	if mangaURL == "" {
		chapterAddress, err := siteURL(base, address)
		if err != nil {
			return "", err
		}
		chapterAddressURL, err := url.Parse(chapterAddress)
		if err != nil || !comizySameSite(baseURL, chapterAddressURL) {
			return "", errors.New("Comizy chapter URL is outside the registered source")
		}
		parts := strings.Split(strings.Trim(chapterAddressURL.Path, "/"), "/")
		if len(parts) != 2 || !comizyPathPartPattern.MatchString(parts[0]) || !comizyKnownChapterSlug(parts[1]) || !comizyPathPartPattern.MatchString(parts[1]) {
			return "", errors.New("Comizy chapter URL is not a chapter page")
		}
		chapterAddressURL.Path = "/" + parts[0]
		chapterAddressURL.RawPath = ""
		chapterAddressURL.RawQuery = ""
		chapterAddressURL.Fragment = ""
		mangaURL = chapterAddressURL.String()
	}
	seriesURL, err := url.Parse(mangaURL)
	if err != nil || !comizySameSite(baseURL, seriesURL) {
		return "", errors.New("Comizy chapter has no valid series URL")
	}
	seriesPath, seriesSlug, ok := comizySeriesPath(seriesURL.Path)
	if !ok {
		return "", errors.New("Comizy chapter has an invalid series path")
	}
	absolute, err := siteURL(mangaURL, address)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(absolute)
	if err != nil || !comizySameSite(baseURL, parsed) {
		return "", errors.New("Comizy chapter URL is outside its registered series")
	}
	parent := strings.TrimSuffix(parsed.Path, "/")
	chapterSlug := strings.TrimPrefix(parent, strings.TrimSuffix(seriesPath, "/")+"/")
	if chapterSlug == parent || !comizyPathPartPattern.MatchString(chapterSlug) || strings.Contains(chapterSlug, "/") {
		return "", errors.New("Comizy chapter URL is outside its registered series")
	}
	if slug != "" && !strings.EqualFold(strings.Trim(slug, "/"), chapterSlug) {
		return "", errors.New("Comizy chapter slug does not match its URL")
	}
	if seriesSlug == "" {
		return "", errors.New("Comizy chapter series slug is empty")
	}
	parsed.Scheme = baseURL.Scheme
	parsed.Host = baseURL.Host
	parsed.Path = strings.TrimSuffix(seriesPath, "/") + "/" + chapterSlug
	parsed.RawPath = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func comizyImageURL(base, chapterURL, address string) (string, error) {
	resolved, err := siteURL(chapterURL, address)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(resolved)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" {
		return "", errors.New("Comizy image URL is invalid")
	}
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Hostname() == "" {
		return "", errors.New("Comizy base URL is invalid")
	}
	if comizySameSite(baseURL, parsed) && parsed.Scheme == baseURL.Scheme {
		return parsed.String(), nil
	}
	host := normalizeSourceHost(parsed.Hostname())
	if parsed.Scheme != "https" || !(comizyHostHasSuffix(host, "cmzcdn.site") || comizyHostHasSuffix(host, "cmzcdnb.site")) {
		return "", errors.New("Comizy image URL is outside the registered image hosts")
	}
	return parsed.String(), nil
}

func comizyHostHasSuffix(host, suffix string) bool {
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}

func comizySameSite(base, candidate *url.URL) bool {
	return candidate != nil && candidate.User == nil && normalizeSourceHost(base.Hostname()) == normalizeSourceHost(candidate.Hostname())
}

func comizyPageAddress(raw json.RawMessage) (string, error) {
	var address string
	if err := json.Unmarshal(raw, &address); err == nil {
		return strings.TrimSpace(address), nil
	}
	var page comizyPageData
	if err := json.Unmarshal(raw, &page); err != nil {
		return "", fmt.Errorf("decode Comizy image page: %w", err)
	}
	address = strings.TrimSpace(page.URL)
	if address == "" {
		address = strings.TrimSpace(page.Src)
	}
	return address, nil
}

func decodeComizyNextData(doc *html.Node, result *comizyNextData) error {
	var raw string
	walk(doc, func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "script" && attribute(node, "id") == "__NEXT_DATA__" && node.FirstChild != nil {
			raw = node.FirstChild.Data
		}
	})
	if raw == "" {
		return errors.New("Comizy page did not include its __NEXT_DATA__ payload")
	}
	if err := json.Unmarshal([]byte(raw), result); err != nil {
		return fmt.Errorf("decode Comizy page data: %w", err)
	}
	return nil
}
