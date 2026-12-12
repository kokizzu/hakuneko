package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
)

const nhentaiUserAgent = "HakuNeko-Modern/1.0 (+https://github.com/kokizzu/Hakuneko)"
const nhentaiCatalogSearchInterval = 7 * time.Second

var nhentaiCatalogSearchRequest = struct {
	sync.Mutex
	last time.Time
}{}

type nhentaiConnector struct {
	base        string
	minInterval time.Duration

	requestMu      sync.Mutex
	lastAPIRequest time.Time

	cacheMu     sync.RWMutex
	galleries   map[string]nhentaiGallery
	imageServer []string
}

type nhentaiGallery struct {
	ID       int64         `json:"id"`
	MediaID  string        `json:"media_id"`
	Title    nhentaiTitle  `json:"title"`
	NumPages int           `json:"num_pages"`
	Pages    []nhentaiPage `json:"pages"`
	Images   struct {
		Pages []struct {
			Type string `json:"t"`
		} `json:"pages"`
	} `json:"images"`
	Tags []struct {
		Type string `json:"type"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"tags"`
}

type nhentaiTitle struct {
	English  string `json:"english"`
	Pretty   string `json:"pretty"`
	Japanese string `json:"japanese"`
}

type nhentaiPage struct {
	Number int    `json:"number"`
	Path   string `json:"path"`
}

type nhentaiSearchResponse struct {
	Result []nhentaiSearchResult `json:"result"`
}

type nhentaiSearchResult struct {
	ID            int64  `json:"id"`
	EnglishTitle  string `json:"english_title"`
	JapaneseTitle string `json:"japanese_title"`
}

func (nhentaiConnector) ID() string { return "nhentai" }

func (c *nhentaiConnector) SearchManga(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	if err := waitForNHentaiCatalogSearch(ctx); err != nil {
		return nil, err
	}

	searchURL, err := url.Parse(strings.TrimRight(c.base, "/") + "/api/v2/search")
	if err != nil {
		return nil, err
	}
	params := searchURL.Query()
	params.Set("query", query)
	params.Set("page", "1")
	searchURL.RawQuery = params.Encode()

	address := searchURL.String()
	body, err := fetchBytesWithUserAgent(ctx, client, address, strings.TrimRight(c.base, "/")+"/", nhentaiUserAgent, 8<<20)
	if err != nil {
		return nil, fmt.Errorf("nHentai catalog search: %w", err)
	}
	var response nhentaiSearchResponse
	if err := decodeJSONResponse(address, body, &response); err != nil {
		return nil, fmt.Errorf("nHentai catalog search: %w", err)
	}

	items := make([]CatalogManga, 0, len(response.Result))
	seen := make(map[int64]struct{}, len(response.Result))
	for _, result := range response.Result {
		if result.ID < 1 {
			continue
		}
		if _, duplicate := seen[result.ID]; duplicate {
			continue
		}
		title := strings.TrimSpace(result.EnglishTitle)
		if title == "" {
			title = strings.TrimSpace(result.JapaneseTitle)
		}
		if title == "" {
			continue
		}
		seen[result.ID] = struct{}{}
		id := strconv.FormatInt(result.ID, 10)
		items = append(items, CatalogManga{
			ID:    id,
			Title: title,
			URL:   strings.TrimRight(c.base, "/") + "/g/" + id + "/",
		})
	}
	sort.Slice(items, func(i, j int) bool {
		left, right := strings.ToLower(items[i].Title), strings.ToLower(items[j].Title)
		if left == right {
			return items[i].ID < items[j].ID
		}
		return left < right
	})
	return items, nil
}

func waitForNHentaiCatalogSearch(ctx context.Context) error {
	nhentaiCatalogSearchRequest.Lock()
	defer nhentaiCatalogSearchRequest.Unlock()
	if wait := time.Until(nhentaiCatalogSearchRequest.last.Add(nhentaiCatalogSearchInterval)); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	nhentaiCatalogSearchRequest.last = time.Now()
	return nil
}

func (c *nhentaiConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	id, err := nhentaiGalleryID(bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	gallery, err := c.loadGallery(ctx, client, id)
	if err != nil {
		return nil, err
	}
	if gallery.NumPages < 1 || len(gallery.Pages) == 0 {
		return nil, errors.New("nHentai gallery has no page images")
	}
	title := strings.TrimSpace(firstNonEmpty(gallery.Title.English, gallery.Title.Pretty, gallery.Title.Japanese))
	if title == "" {
		title = "nHentai gallery " + id
	}
	tags := make([]string, 0, len(gallery.Tags))
	for _, tag := range gallery.Tags {
		if name := strings.TrimSpace(tag.Name); name != "" {
			tags = append(tags, name)
		}
	}
	return []Chapter{{ID: id, Title: "Oneshot", Language: nhentaiLanguage(gallery.Tags), MangaTitle: title, MangaTags: tags}}, nil
}

func (c *nhentaiConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	id, err := nhentaiGalleryID(chapter.ID)
	if err != nil {
		return nil, err
	}
	gallery, err := c.loadGallery(ctx, client, id)
	if err != nil {
		return nil, err
	}
	servers, err := c.loadImageServers(ctx, client)
	if err != nil {
		return nil, err
	}
	referer := strings.TrimRight(c.base, "/") + "/g/" + id + "/"
	pages := make([]Page, 0, len(gallery.Pages))
	for _, image := range gallery.Pages {
		imageURL, err := nhentaiImageURL(servers, image.Path, gallery.MediaID, image.Number)
		if err != nil {
			return nil, fmt.Errorf("resolve nHentai page %d: %w", image.Number, err)
		}
		pages = append(pages, Page{URL: imageURL, Referer: referer})
	}
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("nHentai gallery has no page images")
	}
	return pages, nil
}

func nhentaiGalleryID(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", errors.New("nHentai gallery URL or ID is required")
	}
	id := value
	if parsed, err := url.Parse(value); err == nil && parsed.Hostname() != "" {
		segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if len(segments) != 2 || segments[0] != "g" {
			return "", errors.New("nHentai URL must point to /g/{gallery-id}/")
		}
		id = segments[1]
	}
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return "", errors.New("nHentai gallery ID must be numeric")
	}
	return id, nil
}

func (c *nhentaiConnector) loadGallery(ctx context.Context, client *http.Client, id string) (nhentaiGallery, error) {
	c.cacheMu.RLock()
	gallery, found := c.galleries[id]
	c.cacheMu.RUnlock()
	if found {
		return gallery, nil
	}
	if err := c.waitForAPI(ctx); err != nil {
		return nhentaiGallery{}, err
	}
	address := strings.TrimRight(c.base, "/") + "/api/v2/galleries/" + url.PathEscape(id)
	body, err := fetchBytesWithUserAgent(ctx, client, address, strings.TrimRight(c.base, "/")+"/", nhentaiUserAgent, 24<<20)
	if err != nil {
		return nhentaiGallery{}, err
	}
	var response nhentaiGallery
	if err := decodeJSONResponse(address, body, &response); err != nil {
		return nhentaiGallery{}, err
	}
	if response.ID == 0 || response.ID != mustParseGalleryID(id) {
		return nhentaiGallery{}, errors.New("nHentai returned metadata for a different gallery")
	}
	if len(response.Pages) == 0 {
		response.Pages = legacyNHentaiPages(response)
	}
	if len(response.Pages) == 0 || response.NumPages < 1 {
		return nhentaiGallery{}, errors.New("nHentai gallery metadata has no pages")
	}
	c.cacheMu.Lock()
	if c.galleries == nil {
		c.galleries = make(map[string]nhentaiGallery)
	}
	c.galleries[id] = response
	c.cacheMu.Unlock()
	return response, nil
}

func (c *nhentaiConnector) loadImageServers(ctx context.Context, client *http.Client) ([]string, error) {
	c.cacheMu.RLock()
	servers := append([]string(nil), c.imageServer...)
	c.cacheMu.RUnlock()
	if len(servers) > 0 {
		return servers, nil
	}
	if err := c.waitForAPI(ctx); err != nil {
		return nil, err
	}
	address := strings.TrimRight(c.base, "/") + "/api/v2/cdn"
	body, err := fetchBytesWithUserAgent(ctx, client, address, strings.TrimRight(c.base, "/")+"/", nhentaiUserAgent, 1<<20)
	if err != nil {
		return nil, err
	}
	var response struct {
		ImageServers []string `json:"image_servers"`
	}
	if err := decodeJSONResponse(address, body, &response); err != nil {
		return nil, err
	}
	for _, server := range response.ImageServers {
		server = strings.TrimSpace(server)
		if server == "" {
			continue
		}
		if !strings.Contains(server, "://") {
			server = "https://" + server
		}
		parsed, err := url.Parse(server)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" || parsed.User != nil {
			continue
		}
		servers = append(servers, strings.TrimRight(parsed.String(), "/"))
	}
	if len(servers) == 0 {
		return nil, errors.New("nHentai CDN response has no usable image servers")
	}
	c.cacheMu.Lock()
	c.imageServer = append([]string(nil), servers...)
	c.cacheMu.Unlock()
	return servers, nil
}

func (c *nhentaiConnector) waitForAPI(ctx context.Context) error {
	if c.minInterval <= 0 {
		return nil
	}
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	if wait := time.Until(c.lastAPIRequest.Add(c.minInterval)); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	c.lastAPIRequest = time.Now()
	return nil
}

func nhentaiImageURL(servers []string, reference, mediaID string, page int) (string, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return "", fmt.Errorf("nHentai page %d metadata has no image path", page)
	}
	if mediaID != "" && !strings.Contains(strings.Trim(reference, "/"), "/") {
		reference = "/galleries/" + url.PathEscape(mediaID) + "/" + reference
	}
	for _, server := range servers {
		base, err := url.Parse(strings.TrimRight(server, "/") + "/")
		if err != nil {
			continue
		}
		candidate, err := url.Parse(reference)
		if err != nil {
			continue
		}
		resolved := base.ResolveReference(candidate)
		if candidate.IsAbs() && !strings.EqualFold(candidate.Hostname(), base.Hostname()) {
			continue
		}
		if resolved.Scheme != "https" && resolved.Scheme != "http" {
			continue
		}
		if resolved.User != nil || !strings.EqualFold(resolved.Hostname(), base.Hostname()) {
			continue
		}
		return safeRemoteURL(base.String(), resolved.String())
	}
	return "", fmt.Errorf("nHentai page %d path is invalid", page)
}

func legacyNHentaiPages(gallery nhentaiGallery) []nhentaiPage {
	pages := make([]nhentaiPage, 0, len(gallery.Images.Pages))
	for index, image := range gallery.Images.Pages {
		extension := nhentaiExtension(image.Type)
		if extension == "" {
			continue
		}
		pages = append(pages, nhentaiPage{Number: index + 1, Path: "/galleries/" + url.PathEscape(gallery.MediaID) + "/" + strconv.Itoa(index+1) + "." + extension})
	}
	return pages
}

func nhentaiExtension(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "j", "jpg", "jpeg":
		return "jpg"
	case "p", "png":
		return "png"
	case "g", "gif":
		return "gif"
	case "w", "webp":
		return "webp"
	default:
		return ""
	}
}

func nhentaiLanguage(tags []struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}) string {
	for _, tag := range tags {
		if !strings.EqualFold(tag.Type, "language") {
			continue
		}
		language := strings.ToLower(strings.TrimSpace(firstNonEmpty(tag.Slug, tag.Name)))
		switch {
		case strings.HasPrefix(language, "english"):
			return "en"
		case strings.HasPrefix(language, "indonesian"):
			return "id"
		default:
			return "other"
		}
	}
	return "other"
}

func mustParseGalleryID(id string) int64 {
	parsed, _ := strconv.ParseInt(id, 10, 64)
	return parsed
}

var _ Connector = (*nhentaiConnector)(nil)
