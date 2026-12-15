package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type SearchResult = CatalogManga

type CatalogManga struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

type mangaCatalogSearcher interface {
	SearchManga(context.Context, *http.Client, string) ([]CatalogManga, error)
}

func supportsCatalogSearch(connector Connector) bool {
	switch source := connector.(type) {
	case siteConnector:
		switch source.kind {
		case "wordpress", "mangahere", "mangatown", "mangabat", "mangapill", "mangakatana", "xcomic", "xoxocomic", "ocecomic", "komascans", "mangafreak", "mangaraw", "komiku", "webtoon", "nexustoon", "roliascan", "asura", "mangadot", "comic-easel", "dynasty", "mangak":
			return true
		case "mangastream":
			return source.id == "komikindo" || source.id == "komikindoid" || source.id == "komikcast"
		default:
			return false
		}
	case sourceFallbackConnector:
		return supportsCatalogSearch(source.primary)
	}
	_, ok := connector.(mangaCatalogSearcher)
	return ok
}

func SearchMangaCatalog(ctx context.Context, connectorID, query string) ([]CatalogManga, error) {
	connector, ok := NewConnectors()[strings.ToLower(strings.TrimSpace(connectorID))]
	if !ok {
		return nil, fmt.Errorf("unknown manga source %q", connectorID)
	}
	searcher, ok := connector.(mangaCatalogSearcher)
	if !ok {
		return nil, fmt.Errorf("%s does not support catalog search in the Go app", connectorID)
	}
	client := newUpstreamRateLimitedClient(45*time.Second, nil)
	if strings.EqualFold(strings.TrimSpace(connectorID), "mangadex") {
		client = newMangaDexRateLimitedClient(45*time.Second, nil)
	}
	return searcher.SearchManga(ctx, client, query)
}

func (m mangaDexConnector) SearchManga(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	uri, err := url.Parse(m.apiURL("/manga"))
	if err != nil {
		return nil, err
	}
	params := uri.Query()
	params.Set("title", query)
	params.Set("limit", "100")
	params.Set("order[relevance]", "desc")
	uri.RawQuery = params.Encode()
	var response mangaDexSearchResponse
	if err := fetchMangaDexJSON(ctx, client, uri.String(), "https://mangadex.org", &response); err != nil {
		return nil, err
	}
	items := make([]CatalogManga, 0, len(response.Data))
	seen := make(map[string]struct{}, len(response.Data))
	for _, result := range response.Data {
		if result.ID == "" {
			continue
		}
		if _, duplicate := seen[result.ID]; duplicate {
			continue
		}
		title := strings.TrimSpace(result.Attributes.Title["en"])
		if title == "" {
			for _, translations := range result.Attributes.AltTitles {
				title = strings.TrimSpace(translations["en"])
				if title != "" {
					break
				}
			}
		}
		if title == "" {
			title = firstLocalizedTitle(result.Attributes.Title)
		}
		if title == "" {
			for _, translations := range result.Attributes.AltTitles {
				title = firstLocalizedTitle(translations)
				if title != "" {
					break
				}
			}
		}
		if title == "" {
			continue
		}
		seen[result.ID] = struct{}{}
		items = append(items, CatalogManga{ID: result.ID, Title: title, URL: "https://mangadex.org/title/" + url.PathEscape(result.ID)})
	}
	sort.Slice(items, func(i, j int) bool { return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title) })
	return items, nil
}

func (c comicKConnector) SearchManga(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	apiURL := strings.TrimRight(c.catalogAPIURL, "/")
	if apiURL == "" {
		apiURL = "https://api.comick.dev"
	}
	searchURL, err := url.Parse(apiURL + "/v1.0/search")
	if err != nil {
		return nil, err
	}
	params := searchURL.Query()
	params.Set("q", query)
	params.Set("type", "comic")
	params.Set("limit", "100")
	searchURL.RawQuery = params.Encode()

	var response []struct {
		HID   string `json:"hid"`
		Slug  string `json:"slug"`
		Title string `json:"title"`
	}
	if err := fetchJSON(ctx, client, searchURL.String(), "https://comick.dev/", &response); err != nil {
		return nil, fmt.Errorf("Comick catalog search: %w", err)
	}
	items := make([]CatalogManga, 0, len(response))
	seen := make(map[string]struct{}, len(response))
	for _, result := range response {
		hid := strings.TrimSpace(result.HID)
		slug := strings.TrimSpace(result.Slug)
		title := strings.TrimSpace(result.Title)
		if hid == "" || slug == "" || title == "" {
			continue
		}
		if _, duplicate := seen[slug]; duplicate {
			continue
		}
		seen[slug] = struct{}{}
		items = append(items, CatalogManga{
			ID:    hid,
			Title: title,
			URL:   "https://comick.dev/comic/" + url.PathEscape(slug) + "?hid=" + url.QueryEscape(hid),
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

func (c siteConnector) SearchManga(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	if !supportsCatalogSearch(c) {
		return nil, fmt.Errorf("%s does not support catalog search", c.id)
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	if c.id == "komikcast" {
		return komikcastCatalogSearch(ctx, client, c.base, query)
	}
	if c.kind == "ocecomic" {
		return ocecomicCatalogSearch(ctx, client, c.base, query)
	}
	if c.kind == "komascans" {
		return c.searchKomaScans(ctx, client, query)
	}
	if c.kind == "nexustoon" {
		return nexusToonSearchManga(ctx, client, c.base, query)
	}
	if c.kind == "roliascan" {
		return roliaScanSearchManga(ctx, client, c.base, query)
	}
	if c.kind == "asura" {
		return asuraCatalogSearch(ctx, client, c.base, query)
	}
	if c.kind == "mangak" {
		return c.searchMangaK(ctx, client, query)
	}
	referer := c.base
	if c.kind == "mangabat" {
		if client == nil {
			client = &http.Client{}
		}
		sessionClient := *client
		if sessionClient.Jar == nil {
			jar, err := cookiejar.New(nil)
			if err != nil {
				return nil, err
			}
			sessionClient.Jar = jar
		}
		client = &sessionClient
		homeURL := strings.TrimRight(c.base, "/") + "/"
		if _, err := fetchHTML(ctx, client, homeURL, homeURL); err != nil {
			return nil, err
		}
		referer = homeURL
	}
	searchURL, err := url.Parse(c.base)
	if err != nil {
		return nil, err
	}
	params := searchURL.Query()
	switch c.kind {
	case "wordpress":
		params.Set("s", query)
		params.Set("post_type", "wp-manga")
	case "komiku":
		params.Set("s", query)
		params.Set("post_type", "manga")
	case "webtoon":
		searchURL.Path = "/en/search"
		params.Set("keyword", query)
	case "xoxocomic":
		searchURL.Path = "/search-comic"
		params.Set("keyword", query)
	case "mangastream":
		params.Set("s", query)
	case "mangabat":
		rawPath := "/search/story/" + url.PathEscape(query)
		decodedPath, pathErr := url.PathUnescape(rawPath)
		if pathErr != nil {
			return nil, pathErr
		}
		searchURL.Path = decodedPath
		searchURL.RawPath = rawPath
	case "mangapill":
		searchURL.Path = "/search"
		params.Set("q", query)
	case "mangadot":
		searchURL.Path = "/search"
		params.Set("search", query)
	case "mangahere", "mangatown":
		searchURL.Path = "/search"
		params.Set("name", query)
	case "mangakatana":
		params.Set("search", query)
	case "xcomic":
		searchURL.Path = "/search"
		params.Set("keyword", query)
	case "mangafreak":
		rawPath := "/Find/" + url.PathEscape(strings.ToLower(query))
		decodedPath, pathErr := url.PathUnescape(rawPath)
		if pathErr != nil {
			return nil, pathErr
		}
		searchURL.Path = decodedPath
		searchURL.RawPath = rawPath
	case "mangaraw":
		searchURL.Path = "/search/"
		params.Set("search", query)
	case "comic-easel":
		searchURL.Path = "/"
		params.Set("s", query)
	case "dynasty":
		searchURL.Path = "/search"
		params.Set("q", query)
	}
	searchURL.RawQuery = params.Encode()
	doc, err := fetchHTML(ctx, client, searchURL.String(), referer)
	if err != nil {
		return nil, err
	}

	baseURL, err := url.Parse(c.base)
	if err != nil {
		return nil, err
	}
	if c.kind == "komiku" {
		searchBase, parseErr := url.Parse(searchURL.String())
		if parseErr != nil {
			return nil, parseErr
		}
		resultsURL := ""
		walk(doc, func(node *html.Node) {
			if resultsURL != "" || node.Type != html.ElementNode {
				return
			}
			address := attribute(node, "hx-get")
			endpoint, endpointErr := url.Parse(address)
			if address == "" || endpointErr != nil {
				return
			}
			endpoint = searchBase.ResolveReference(endpoint)
			query := endpoint.Query()
			if query.Get("s") != "" && query.Get("post_type") == "manga" {
				resultsURL = endpoint.String()
			}
		})
		if resultsURL == "" {
			return nil, errors.New("Komiku search page did not expose its result endpoint")
		}
		endpoint, parseErr := url.Parse(resultsURL)
		if parseErr != nil {
			return nil, parseErr
		}
		endpointHost := strings.ToLower(endpoint.Hostname())
		if endpointHost != "api.komiku.org" && !sourceHostMatches(c.id, baseURL.Hostname(), endpointHost) {
			return nil, fmt.Errorf("Komiku search endpoint uses unexpected host %q", endpointHost)
		}
		doc, err = fetchHTML(ctx, client, endpoint.String(), searchURL.String())
		if err != nil {
			return nil, err
		}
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
		absolute, resolveErr := siteURL(c.base, address)
		if resolveErr != nil {
			return
		}
		parsed, parseErr := url.Parse(absolute)
		if parseErr != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || !sourceHostMatches(c.id, baseURL.Hostname(), parsed.Hostname()) || strings.Trim(parsed.Path, "/") == "" {
			return
		}
		catalogKind := c.kind
		if c.id == "zazamanga" {
			catalogKind = "zazamanga"
		}
		if !catalogResultLinkMatches(catalogKind, node, parsed.Path) {
			return
		}
		parsed.Fragment = ""
		if c.kind == "webtoon" {
			titleNo := parsed.Query().Get("title_no")
			if titleNo == "" {
				return
			}
			parsed.RawQuery = url.Values{"title_no": {titleNo}}.Encode()
		} else {
			parsed.RawQuery = ""
		}
		canonicalURL := parsed.String()
		resultID := canonicalURL
		seenID := canonicalURL
		if c.kind == "comic-easel" {
			seriesSlug, ok := comicEaselSeriesSlug(parsed.Path)
			if !ok || seriesSlug != comicEaselLonerLifeSlug {
				return
			}
			resultID = seriesSlug
			seenID = seriesSlug
		}
		if _, duplicate := seen[seenID]; duplicate {
			return
		}
		title := strings.TrimSpace(cleanText(node))
		if c.kind == "webtoon" {
			if titleNode := descendant(node, func(child *html.Node) bool {
				return child.Type == html.ElementNode && hasClass(child, "title")
			}); titleNode != nil {
				title = strings.TrimSpace(cleanText(titleNode))
			}
		} else if c.kind == "mangadot" {
			if titleNode := descendant(node, func(child *html.Node) bool {
				return child.Type == html.ElementNode && hasCatalogAttribute(child, "data-tl-en")
			}); titleNode != nil {
				title = strings.TrimSpace(cleanText(titleNode))
			}
		} else if c.kind == "comic-easel" {
			title = "Loner Life in Another World"
		}
		if title == "" {
			title = strings.TrimSpace(attribute(node, "title"))
		}
		if title == "" {
			return
		}
		seen[seenID] = struct{}{}
		items = append(items, CatalogManga{ID: resultID, Title: title, URL: canonicalURL})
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

func (c siteConnector) searchKomaScans(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	searchURL, err := url.Parse(c.base)
	if err != nil {
		return nil, err
	}
	searchURL.Path = "/api/search/series"
	locale := strings.ToLower(strings.TrimSpace(c.defaultLanguage))
	if locale == "" || locale == "multi" {
		locale = "en"
	}
	params := searchURL.Query()
	params.Set("q", query)
	params.Set("locale", locale)
	searchURL.RawQuery = params.Encode()
	var response struct {
		Items []struct {
			Title string `json:"title"`
			Href  string `json:"href"`
		} `json:"items"`
	}
	if err := fetchJSON(ctx, client, searchURL.String(), c.base, &response); err != nil {
		return nil, fmt.Errorf("KomaScans catalog search: %w", err)
	}
	baseURL, err := url.Parse(c.base)
	if err != nil {
		return nil, err
	}
	items := make([]CatalogManga, 0, len(response.Items))
	seen := make(map[string]struct{}, len(response.Items))
	wantPathPrefix := "/" + locale + "/series/"
	for _, result := range response.Items {
		if strings.TrimSpace(result.Title) == "" || strings.TrimSpace(result.Href) == "" {
			continue
		}
		absolute, resolveErr := siteURL(c.base, result.Href)
		if resolveErr != nil {
			continue
		}
		parsed, parseErr := url.Parse(absolute)
		if parseErr != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || !sourceHostMatches(c.id, baseURL.Hostname(), parsed.Hostname()) || !strings.HasPrefix(parsed.Path, wantPathPrefix) {
			continue
		}
		parsed.RawQuery = ""
		parsed.Fragment = ""
		canonicalURL := parsed.String()
		if _, duplicate := seen[canonicalURL]; duplicate {
			continue
		}
		seen[canonicalURL] = struct{}{}
		items = append(items, CatalogManga{ID: canonicalURL, Title: strings.TrimSpace(result.Title), URL: canonicalURL})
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

func catalogResultLinkMatches(kind string, node *html.Node, path string) bool {
	switch kind {
	case "wordpress":
		return hasAncestorName(node, "h3") && hasAncestorClass(node, "h4")
	case "zazamanga":
		segments := strings.Split(strings.Trim(path, "/"), "/")
		return len(segments) == 2 && strings.EqualFold(segments[0], "manga") && segments[1] != ""
	case "mangahere":
		return hasAncestorClass(node, "manga-list-4-item-title")
	case "mangatown":
		return hasAncestorClass(node, "title") && hasAncestorClass(node, "manga_pic_list") && strings.HasPrefix(path, "/manga/")
	case "mangakatana":
		return hasAncestorName(node, "h3") && hasAncestorID(node, "book_list") && strings.HasPrefix(path, "/manga/")
	case "mangabat":
		return hasAncestorClass(node, "story_name") && strings.HasPrefix(path, "/manga/")
	case "mangapill":
		return strings.HasPrefix(path, "/manga/")
	case "xcomic":
		return strings.HasPrefix(path, "/title/")
	case "xoxocomic":
		return hasAncestorName(node, "h3") && strings.HasPrefix(path, "/comic/")
	case "ocecomic":
		return isOceComicSeriesPath(path)
	case "mangafreak":
		return strings.HasPrefix(strings.ToLower(path), "/manga/")
	case "mangaraw":
		return strings.HasPrefix(strings.ToLower(path), "/manga/")
	case "comic-easel":
		seriesSlug, ok := comicEaselSeriesSlug(path)
		return ok && seriesSlug == comicEaselLonerLifeSlug
	case "komiku":
		return descendant(node, func(child *html.Node) bool {
			return child.Type == html.ElementNode && child.DataAtom == atom.H3
		}) != nil && strings.HasPrefix(strings.ToLower(path), "/manga/")
	case "webtoon":
		return hasClass(node, "_card_item") && strings.HasSuffix(strings.ToLower(path), "/list")
	case "mangastream":
		return hasAncestorName(node, "h3") && strings.HasPrefix(strings.ToLower(path), "/komik/")
	case "mangadot":
		return hasClass(node, "group") && mangaDotMangaPathPattern.MatchString(path)
	case "dynasty":
		return hasClass(node, "name") && hasAncestorClass(node, "chapter-list") && dynastySeriesPathPattern.MatchString(path)
	default:
		return false
	}
}

func hasCatalogAttribute(node *html.Node, name string) bool {
	for _, attr := range node.Attr {
		if attr.Key == name {
			return true
		}
	}
	return false
}

func (c sourceFallbackConnector) SearchManga(ctx context.Context, client *http.Client, query string) ([]CatalogManga, error) {
	searcher, ok := c.primary.(mangaCatalogSearcher)
	if !ok || !supportsCatalogSearch(c.primary) {
		return nil, fmt.Errorf("%s does not support catalog search", c.sourceID)
	}
	return searcher.SearchManga(ctx, client, query)
}

func firstLocalizedTitle(translations map[string]string) string {
	keys := make([]string, 0, len(translations))
	for key := range translations {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if title := strings.TrimSpace(translations[key]); title != "" {
			return title
		}
	}
	return ""
}
