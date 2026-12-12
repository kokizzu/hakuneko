package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func webtoonChapterListDocs(ctx context.Context, client *http.Client, listingURL, referer string, first *html.Node) ([]*html.Node, error) {
	listing, err := url.Parse(listingURL)
	if err != nil {
		return nil, err
	}
	titleNo := listing.Query().Get("title_no")
	if titleNo == "" {
		return []*html.Node{first}, nil
	}

	lastPage := 1
	tooManyPages := false
	walk(first, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		href, err := url.Parse(attribute(node, "href"))
		if err != nil || href.String() == "" {
			return
		}
		candidate := listing.ResolveReference(href)
		if !sourceHostMatches("webtoon", listing.Hostname(), candidate.Hostname()) || candidate.Path != listing.Path {
			return
		}
		query := candidate.Query()
		if query.Get("title_no") != titleNo {
			return
		}
		page, err := strconv.Atoi(query.Get("page"))
		if err != nil || page <= lastPage {
			return
		}
		if page > 100 {
			tooManyPages = true
			return
		}
		lastPage = page
	})
	if tooManyPages {
		return nil, fmt.Errorf("Webtoon catalog pagination exceeds 100 pages")
	}

	docs := make([]*html.Node, 0, lastPage)
	docs = append(docs, first)
	for page := 2; page <= lastPage; page++ {
		pageURL, err := url.Parse(listingURL)
		if err != nil {
			return nil, err
		}
		query := pageURL.Query()
		query.Set("page", strconv.Itoa(page))
		pageURL.RawQuery = query.Encode()
		doc, err := fetchHTML(ctx, client, pageURL.String(), referer)
		if err != nil {
			return nil, fmt.Errorf("load Webtoon episode-list page %d: %w", page, err)
		}
		docs = append(docs, doc)
	}
	return docs, nil
}
