package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const asuraCatalogUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

func asuraCatalogSearch(ctx context.Context, client *http.Client, siteBase, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}

	searchURL, err := url.Parse("https://api.asurascans.com/api/search")
	if err != nil {
		return nil, err
	}
	params := searchURL.Query()
	params.Set("q", query)
	searchURL.RawQuery = params.Encode()

	siteURL, err := url.Parse(siteBase)
	if err != nil || siteURL.Hostname() == "" {
		return nil, fmt.Errorf("invalid Asura site URL %q", siteBase)
	}
	siteOrigin := siteURL.Scheme + "://" + siteURL.Host

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, searchURL.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", asuraCatalogUserAgent)
	request.Header.Set("Accept", "application/json,*/*")
	request.Header.Set("Origin", siteOrigin)
	request.Header.Set("Referer", strings.TrimRight(siteOrigin, "/")+"/comics/")
	body, _, err := fetchRequestBytes(ctx, client, request, 24<<20)
	if err != nil {
		return nil, err
	}

	var response struct {
		Data []struct {
			Title     string `json:"title"`
			PublicURL string `json:"public_url"`
		} `json:"data"`
	}
	if err := decodeJSONResponse(searchURL.String(), body, &response); err != nil {
		return nil, err
	}

	items := make([]CatalogManga, 0, len(response.Data))
	seen := make(map[string]struct{}, len(response.Data))
	for _, result := range response.Data {
		title := strings.TrimSpace(result.Title)
		if title == "" || strings.TrimSpace(result.PublicURL) == "" {
			continue
		}
		address := siteURL.ResolveReference(&url.URL{Path: result.PublicURL})
		// public_url is normally a relative path. Also accept absolute URLs only
		// when they still point at an indexed Asura host, and canonicalize them
		// back to the configured source origin before saving the catalog result.
		if strings.Contains(result.PublicURL, "://") {
			var parseErr error
			address, parseErr = url.Parse(result.PublicURL)
			if parseErr != nil || address.User != nil || !sourceHostMatches("asurascans", siteURL.Hostname(), address.Hostname()) {
				continue
			}
		}
		if address.User != nil || (address.Scheme != "https" && address.Scheme != "http") {
			continue
		}
		parts := strings.Split(strings.Trim(address.Path, "/"), "/")
		if len(parts) != 2 || parts[0] != "comics" || parts[1] == "" {
			continue
		}
		address.Scheme = siteURL.Scheme
		address.Host = siteURL.Host
		address.Path = "/" + strings.Join(parts, "/")
		address.RawPath = ""
		address.RawQuery = ""
		address.Fragment = ""
		canonicalURL := address.String()
		if _, duplicate := seen[canonicalURL]; duplicate {
			continue
		}
		seen[canonicalURL] = struct{}{}
		items = append(items, CatalogManga{ID: canonicalURL, Title: title, URL: canonicalURL})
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
