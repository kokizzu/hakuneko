package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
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
	client := &http.Client{Timeout: 45 * time.Second}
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
