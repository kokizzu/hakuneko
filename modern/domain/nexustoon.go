package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type nexusToonComic struct {
	Slug      string          `json:"slug"`
	Title     string          `json:"title"`
	AltTitles []string        `json:"altTitles"`
	Author    json.RawMessage `json:"author"`
}

func nexusToonAuthorNames(author json.RawMessage) []string {
	var single string
	if err := json.Unmarshal(author, &single); err == nil {
		if strings.TrimSpace(single) == "" {
			return nil
		}
		return []string{single}
	}
	var multiple []string
	if err := json.Unmarshal(author, &multiple); err != nil {
		return nil
	}
	names := make([]string, 0, len(multiple))
	for _, name := range multiple {
		if strings.TrimSpace(name) != "" {
			names = append(names, name)
		}
	}
	return names
}

func nexusToonMetadataFromHTML(doc *html.Node, fallbackTitle string) (string, []string) {
	title, tags := mangaMetadataFromHTML(doc, fallbackTitle)
	var heading *html.Node
	walk(doc, func(node *html.Node) {
		if heading == nil && node.Type == html.ElementNode && node.DataAtom == atom.H1 {
			heading = node
		}
	})
	if heading == nil {
		return title, tags
	}
	var genreTags []string
	for sibling := heading.NextSibling; sibling != nil; sibling = sibling.NextSibling {
		if sibling.Type != html.ElementNode {
			continue
		}
		if sibling.DataAtom == atom.Div {
			walk(sibling, func(node *html.Node) {
				if node.Type != html.ElementNode || node.DataAtom != atom.A {
					return
				}
				parsed, err := url.Parse(attribute(node, "href"))
				if err != nil || parsed.Query().Get("genre") == "" {
					return
				}
				if tag := strings.TrimSpace(cleanText(node)); plausibleMangaTag(tag) {
					genreTags = append(genreTags, tag)
				}
			})
		}
		break
	}
	return title, mergeTags(tags, genreTags)
}

func nexusToonChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, base)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasClass(node, "chapter-row") {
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
		title := ""
		if titleNode := descendant(node, func(candidate *html.Node) bool {
			return candidate.Type == html.ElementNode && hasClass(candidate, "truncate")
		}); titleNode != nil {
			title = cleanText(titleNode)
		}
		if title == "" {
			if number := strings.TrimSpace(attribute(node, "data-num")); number != "" {
				title = "Chapter " + number
			}
		}
		if title == "" {
			return
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "en"})
	})
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("NexusToon series page contains no chapter links")
	}
	title, tags := nexusToonMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func nexusToonPages(ctx context.Context, client *http.Client, chapterURL string) ([]Page, error) {
	pages, err := pagesFromHTML(ctx, client, chapterURL, chapterURL, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.DataAtom == atom.Img && hasClass(node, "nx-manga-page")
	})
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return nil, errors.New("NexusToon reader returned no chapter page images")
	}
	return pages, nil
}

func nexusToonSearchManga(ctx context.Context, client *http.Client, base, query string) ([]CatalogManga, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("catalog search query is empty")
	}
	address, err := siteURL(base, "/data/comics.json")
	if err != nil {
		return nil, err
	}
	var catalog []nexusToonComic
	if err := fetchJSON(ctx, client, address, strings.TrimRight(base, "/"), &catalog); err != nil {
		return nil, err
	}
	terms := strings.Fields(strings.ToLower(query))
	results := make([]CatalogManga, 0)
	for _, comic := range catalog {
		if strings.TrimSpace(comic.Slug) == "" || strings.TrimSpace(comic.Title) == "" {
			continue
		}
		searchFields := append([]string{comic.Title}, comic.AltTitles...)
		searchFields = append(searchFields, nexusToonAuthorNames(comic.Author)...)
		searchText := strings.ToLower(strings.Join(searchFields, " "))
		matched := true
		for _, term := range terms {
			if !strings.Contains(searchText, term) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		titleURL := strings.TrimRight(base, "/") + "/comic/" + url.PathEscape(comic.Slug) + "/"
		results = append(results, CatalogManga{ID: titleURL, Title: comic.Title, URL: titleURL})
	}
	return results, nil
}
