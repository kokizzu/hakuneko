package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
)

const mangakAPIURL = "https://api.mangak.io"

type mangakNextData struct {
	Props struct {
		PageProps struct {
			SiteConfig struct {
				APIURL string `json:"apiUrl"`
			} `json:"siteConfig"`
			InitialManga   *mangakMangaData   `json:"initialManga"`
			InitialChapter *mangakChapterData `json:"initialChapter"`
			SSRItems       []mangakSearchItem `json:"ssrItems"`
		} `json:"pageProps"`
	} `json:"props"`
}

type mangakMangaData struct {
	ID       string               `json:"id"`
	Name     string               `json:"name"`
	CV       int64                `json:"cv"`
	Chapters []mangakChapterEntry `json:"chapters"`
	Stats    struct {
		ChaptersCount int `json:"chaptersCount"`
	} `json:"stats"`
	Genres       []mangakLabel `json:"genres"`
	Tags         []mangakLabel `json:"tags"`
	Themes       []mangakLabel `json:"themes"`
	Demographics []mangakLabel `json:"demographics"`
}

type mangakLabel struct {
	Name string `json:"name"`
}

type mangakChapterEntry struct {
	ID   string `json:"id"`
	URL  string `json:"url"`
	Name string `json:"name"`
}

type mangakChapterData struct {
	Images []string          `json:"images"`
	Pages  []mangakPageImage `json:"pages"`
}

type mangakPageImage struct {
	URL string `json:"url"`
}

type mangakSearchItem struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Name  string `json:"name"`
	Title string `json:"title"`
}

type mangakChapterListResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    *struct {
		Chapters []mangakChapterEntry `json:"chapters"`
	} `json:"data"`
}

func (c siteConnector) searchMangaK(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	searchURL, err := url.Parse(c.base)
	if err != nil {
		return nil, err
	}
	searchURL.Path = "/search"
	params := searchURL.Query()
	params.Set("q", query)
	searchURL.RawQuery = params.Encode()

	doc, err := fetchHTML(ctx, client, searchURL.String(), c.base)
	if err != nil {
		return nil, err
	}
	var data mangakNextData
	if err := decodeMangaKNextData(doc, &data); err != nil {
		return nil, err
	}

	items := make([]CatalogManga, 0, len(data.Props.PageProps.SSRItems))
	seen := make(map[string]struct{}, len(data.Props.PageProps.SSRItems))
	for _, result := range data.Props.PageProps.SSRItems {
		address, err := mangakTitleURL(c.base, result.URL)
		if err != nil {
			continue
		}
		title := strings.TrimSpace(result.Name)
		if title == "" {
			title = strings.TrimSpace(result.Title)
		}
		if title == "" {
			continue
		}
		if _, duplicate := seen[address]; duplicate {
			continue
		}
		seen[address] = struct{}{}
		items = append(items, CatalogManga{ID: address, Title: title, URL: address})
	}
	return items, nil
}

func mangakChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := mangakTitleURL(base, bookmark.MangaID)
	if err != nil {
		return nil, fmt.Errorf("MangaK title URL: %w", err)
	}
	doc, err := fetchHTML(ctx, client, mangaURL, base)
	if err != nil {
		return nil, err
	}
	var data mangakNextData
	if err := decodeMangaKNextData(doc, &data); err != nil {
		return nil, err
	}
	manga := data.Props.PageProps.InitialManga
	if manga == nil || strings.TrimSpace(manga.ID) == "" {
		return nil, errors.New("MangaK title page did not expose its manga data")
	}

	apiBase, err := mangakAPIBase(data.Props.PageProps.SiteConfig.APIURL, base)
	if err != nil {
		return nil, err
	}
	apiURL, err := mangakChapterListURL(apiBase, manga.ID, manga.CV)
	if err != nil {
		return nil, err
	}
	var response mangakChapterListResponse
	apiErr := fetchJSON(ctx, client, apiURL, mangaURL, &response)
	entries := []mangakChapterEntry(nil)
	if apiErr == nil {
		switch {
		case !response.Success:
			message := strings.TrimSpace(response.Message)
			if message == "" {
				message = "unsuccessful API response"
			}
			apiErr = errors.New(message)
		case response.Data == nil:
			apiErr = errors.New("chapter API did not return chapter data")
		case len(response.Data.Chapters) == 0:
			apiErr = errors.New("chapter API returned no chapters")
		default:
			entries = response.Data.Chapters
		}
	}
	if apiErr != nil {
		if manga.Stats.ChaptersCount > len(manga.Chapters) {
			return nil, fmt.Errorf("could not load MangaK's full chapter list (page embeds %d of %d chapters): %w", len(manga.Chapters), manga.Stats.ChaptersCount, apiErr)
		}
		entries = manga.Chapters
	}
	if len(entries) == 0 {
		return nil, errors.New("MangaK returned no chapters")
	}

	tags := mangakTitleTags(manga)
	title := strings.TrimSpace(manga.Name)
	if title == "" {
		title = strings.TrimSpace(bookmark.Title)
	}
	chapters := make([]Chapter, 0, len(entries))
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		chapterURL, err := mangakChapterURL(base, manga.ID, entry.URL)
		if err != nil {
			continue
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: name, Language: "en"})
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("MangaK chapter data did not contain usable chapter links")
	}
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func mangakPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	canonicalURL, err := mangakChapterURL(base, "", chapterURL)
	if err != nil {
		return nil, fmt.Errorf("MangaK chapter URL: %w", err)
	}
	doc, err := fetchHTML(ctx, client, canonicalURL, base)
	if err != nil {
		return nil, err
	}
	var data mangakNextData
	if err := decodeMangaKNextData(doc, &data); err != nil {
		return nil, err
	}
	if data.Props.PageProps.InitialChapter == nil {
		return nil, errors.New("MangaK chapter page did not expose its image list")
	}
	imageURLs := data.Props.PageProps.InitialChapter.Images
	if len(data.Props.PageProps.InitialChapter.Pages) > 0 {
		imageURLs = make([]string, 0, len(data.Props.PageProps.InitialChapter.Pages))
		for _, page := range data.Props.PageProps.InitialChapter.Pages {
			imageURLs = append(imageURLs, page.URL)
		}
	}
	pages := make([]Page, 0, len(imageURLs))
	for _, image := range imageURLs {
		image = strings.TrimSpace(image)
		if image == "" {
			continue
		}
		address, err := siteURL(canonicalURL, image)
		if err != nil {
			continue
		}
		parsed, err := url.Parse(address)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" {
			continue
		}
		pages = append(pages, Page{URL: parsed.String(), Referer: canonicalURL})
	}
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("MangaK chapter page did not contain usable page images")
	}
	return pages, nil
}

func decodeMangaKNextData(doc *html.Node, result *mangakNextData) error {
	var raw string
	walk(doc, func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "script" && attribute(node, "id") == "__NEXT_DATA__" && node.FirstChild != nil {
			raw = node.FirstChild.Data
		}
	})
	if raw == "" {
		return errors.New("MangaK page did not include its __NEXT_DATA__ payload")
	}
	if err := json.Unmarshal([]byte(raw), result); err != nil {
		return fmt.Errorf("decode MangaK page data: %w", err)
	}
	return nil
}

func mangakTitleURL(base, address string) (string, error) {
	absolute, err := siteURL(base, address)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(absolute)
	if err != nil {
		return "", err
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || normalizeSourceHost(parsed.Hostname()) != normalizeSourceHost(baseURL.Hostname()) {
		return "", errors.New("title link is not on the MangaK host")
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 2 || segments[0] != "titles" || segments[1] == "" {
		return "", errors.New("link is not a MangaK title page")
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	parsed.RawPath = ""
	return parsed.String(), nil
}

func mangakChapterURL(base, mangaID, address string) (string, error) {
	absolute, err := siteURL(base, address)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(absolute)
	if err != nil {
		return "", err
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || normalizeSourceHost(parsed.Hostname()) != normalizeSourceHost(baseURL.Hostname()) {
		return "", errors.New("chapter link is not on the MangaK host")
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 3 || segments[0] != "titles" || segments[1] == "" || segments[2] == "" {
		return "", errors.New("link is not a MangaK chapter page")
	}
	if mangaID != "" && !strings.HasPrefix(segments[1], mangaID) {
		return "", errors.New("chapter link does not belong to the MangaK title")
	}
	parsed.Fragment = ""
	parsed.RawPath = ""
	return parsed.String(), nil
}

func mangakAPIBase(configured, siteBase string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		configured = mangakAPIURL
	}
	parsed, err := url.Parse(configured)
	if err != nil {
		return "", fmt.Errorf("invalid MangaK API URL: %w", err)
	}
	site, err := url.Parse(siteBase)
	if err != nil {
		return "", err
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" || parsed.User != nil {
		return "", errors.New("MangaK API URL must be an HTTP(S) endpoint")
	}
	apiHost := normalizeSourceHost(parsed.Hostname())
	siteHost := normalizeSourceHost(site.Hostname())
	if apiHost != "api.mangak.io" && apiHost != siteHost {
		return "", fmt.Errorf("MangaK API URL uses unexpected host %q", apiHost)
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}

func mangakChapterListURL(apiBase, mangaID string, cacheVersion int64) (string, error) {
	if strings.TrimSpace(mangaID) == "" {
		return "", errors.New("MangaK title data has no manga ID")
	}
	parsed, err := url.Parse(apiBase)
	if err != nil {
		return "", err
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/titles/" + url.PathEscape(mangaID) + "/chapters"
	parsed.RawPath = ""
	if cacheVersion > 0 {
		params := parsed.Query()
		params.Set("cv", fmt.Sprint(cacheVersion))
		parsed.RawQuery = params.Encode()
	}
	return parsed.String(), nil
}

func mangakTitleTags(manga *mangakMangaData) []string {
	if manga == nil {
		return nil
	}
	labels := func(items []mangakLabel) []string {
		result := make([]string, 0, len(items))
		for _, item := range items {
			result = append(result, item.Name)
		}
		return result
	}
	return mergeTags(labels(manga.Genres), labels(manga.Tags), labels(manga.Themes), labels(manga.Demographics))
}

func mangakTitleFromURL(parsed *url.URL) string {
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 2 || segments[0] != "titles" {
		return ""
	}
	slug, err := url.PathUnescape(segments[1])
	if err != nil {
		return ""
	}
	parts := strings.SplitN(slug, "-", 2)
	if len(parts) == 2 && len(parts[0]) == 8 {
		slug = parts[1]
	}
	slug = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(slug, "-", " "), "_", " "))
	return strings.Join(strings.Fields(slug), " ")
}
