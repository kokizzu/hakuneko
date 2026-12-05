package domain

import (
	"context"
	"net/http"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func mangaHereChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchMangaHereHTML(ctx, client, mangaURL, base)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasAncestorID(node, "chapterlist") {
			return
		}
		href := attribute(node, "href")
		if href == "" {
			return
		}
		chapterURL, err := siteURL(mangaURL, href)
		if err != nil {
			return
		}
		title := cleanText(node)
		if titleNode := descendant(node, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.DataAtom == atom.P && hasClass(n, "title3")
		}); titleNode != nil {
			title = cleanText(titleNode)
		}
		title = strings.TrimSpace(strings.ReplaceAll(title, bookmark.Title, ""))
		if title != "" {
			chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "en"})
		}
	})
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return uniqueChapters(chapters), nil
}

func fetchMangaHereHTML(ctx context.Context, client *http.Client, requestURL, referer string) (*html.Node, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", browserUserAgent)
	request.Header.Set("Cookie", "isAdult=1")
	request.Header.Set("Referer", strings.TrimRight(referer, "/")+"/")
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	body, _, err := fetchRequestBytes(ctx, client, request, 24<<20)
	if err != nil {
		return nil, err
	}
	return html.Parse(strings.NewReader(string(body)))
}
