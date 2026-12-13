package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func mangaKatanaURL(base, raw string) (string, error) {
	resolved, err := siteURL(base, raw)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(resolved)
	if err != nil {
		return "", err
	}
	root, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	switch normalizeSourceHost(parsed.Hostname()) {
	case "mangakatana.com", "mangakatana.live", "mangakatana.one":
		if normalizeSourceHost(root.Hostname()) == "mangakatana.one" {
			parsed.Scheme = root.Scheme
			parsed.Host = root.Host
		}
	}
	return parsed.String(), nil
}

func mangaKatanaChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := mangaKatanaURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, mangaURL)
	if err != nil {
		return nil, err
	}
	chapters := mangaKatanaChapterLinks(doc, mangaURL, "en", bookmark.Title)
	expectedTotals := make(map[string]int)

	chapterList := descendant(doc, func(node *html.Node) bool {
		return node.Type == html.ElementNode && attribute(node, "id") == "chapterlist"
	})
	if chapterList != nil {
		chaptersURL := attribute(chapterList, "data-chapters-url")
		lists := make([]*html.Node, 0, 2)
		walk(chapterList, func(node *html.Node) {
			if node.Type == html.ElementNode && hasClass(node, "chapter-list-item") {
				lists = append(lists, node)
			}
		})
		for _, list := range lists {
			languageCode := strings.TrimSpace(attribute(list, "data-code"))
			if languageCode == "" {
				continue
			}
			language := strings.ToLower(languageCode)
			if totalText := attribute(list, "data-total"); totalText != "" {
				total, totalErr := strconv.Atoi(totalText)
				if totalErr != nil || total < 0 {
					return nil, fmt.Errorf("MangaKatana chapter list has invalid total %q", totalText)
				}
				if total > 0 {
					expectedTotals[language] = total
				}
			}
			if !strings.EqualFold(attribute(list, "data-has-more"), "true") {
				continue
			}
			offset, parseErr := strconv.Atoi(attribute(list, "data-offset"))
			if parseErr != nil || offset < 0 {
				return nil, fmt.Errorf("MangaKatana chapter list has invalid offset %q", attribute(list, "data-offset"))
			}
			if chaptersURL == "" {
				return nil, errors.New("MangaKatana chapter list has more entries but no batch URL")
			}
			batchURL, urlErr := siteURL(mangaURL, chaptersURL)
			if urlErr != nil {
				return nil, urlErr
			}
			trailingVolume := attribute(list, "data-trailing-volume")
			for batchCount := 0; batchCount < 100; batchCount++ {
				batchAddress, addressErr := mangaKatanaBatchURL(batchURL, languageCode, offset, trailingVolume)
				if addressErr != nil {
					return nil, addressErr
				}
				batchDoc, fetchErr := fetchMangaKatanaBatch(ctx, client, batchAddress, mangaURL)
				if fetchErr != nil {
					return nil, fmt.Errorf("MangaKatana %s chapter batch: %w", language, fetchErr)
				}
				chapters = append(chapters, mangaKatanaChapterLinks(batchDoc, mangaURL, language, bookmark.Title)...)
				meta := descendant(batchDoc, func(node *html.Node) bool {
					return node.Type == html.ElementNode && hasClass(node, "chapter-batch-meta")
				})
				if meta == nil {
					return nil, errors.New("MangaKatana chapter batch omitted pagination metadata")
				}
				if nextVolume := attribute(meta, "data-trailing-volume"); nextVolume != "" {
					trailingVolume = nextVolume
				}
				if totalText := attribute(meta, "data-total"); totalText != "" {
					total, totalErr := strconv.Atoi(totalText)
					if totalErr != nil || total < 0 {
						return nil, fmt.Errorf("MangaKatana chapter batch has invalid total %q", totalText)
					}
					if total > 0 {
						expectedTotals[language] = total
					}
				}
				nextOffset, parseErr := strconv.Atoi(attribute(meta, "data-next-offset"))
				if parseErr != nil || nextOffset <= offset {
					return nil, fmt.Errorf("MangaKatana chapter batch returned invalid next offset %q after %d", attribute(meta, "data-next-offset"), offset)
				}
				offset = nextOffset
				if !strings.EqualFold(attribute(meta, "data-has-more"), "true") {
					break
				}
				if batchCount == 99 {
					return nil, errors.New("MangaKatana chapter list exceeded 100 batches")
				}
			}
		}
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("MangaKatana returned no chapter links")
	}
	for language, expected := range expectedTotals {
		actual := 0
		for _, chapter := range chapters {
			if strings.EqualFold(chapter.Language, language) {
				actual++
			}
		}
		if actual != expected {
			return nil, fmt.Errorf("MangaKatana %s chapter list returned %d of %d chapters", language, actual, expected)
		}
	}
	title, tags := mangaKatanaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func mangaKatanaMetadataFromHTML(doc *html.Node, fallbackTitle string) (string, []string) {
	title, _ := mangaMetadataFromHTML(doc, fallbackTitle)
	var pageTags, structuredTags []string
	var info *html.Node
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode {
			return
		}
		if info == nil && node.DataAtom == atom.Div && hasClass(node, "info") {
			info = node
		}
		if node.DataAtom != atom.Script || !strings.EqualFold(attribute(node, "type"), "application/ld+json") {
			return
		}
		var metadata struct {
			Type  string          `json:"@type"`
			Name  string          `json:"name"`
			Genre json.RawMessage `json:"genre"`
		}
		if json.Unmarshal([]byte(cleanText(node)), &metadata) != nil || !strings.EqualFold(metadata.Type, "Book") {
			return
		}
		if value := strings.TrimSpace(metadata.Name); value != "" {
			title = value
		}
		var genre string
		if json.Unmarshal(metadata.Genre, &genre) == nil {
			structuredTags = mergeTags(strings.Split(genre, ","))
			return
		}
		var genres []string
		if json.Unmarshal(metadata.Genre, &genres) == nil && len(genres) > 0 {
			structuredTags = mergeTags(genres)
		}
	})
	if len(structuredTags) > 0 {
		return title, structuredTags
	}
	if info == nil {
		info = doc
	}
	meta := descendant(info, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.DataAtom == atom.Ul && hasClass(node, "meta")
	})
	if meta != nil {
		walk(meta, func(row *html.Node) {
			if row.Type != html.ElementNode || row.DataAtom != atom.Li {
				return
			}
			label := descendant(row, func(node *html.Node) bool {
				return node.Type == html.ElementNode && hasClass(node, "label")
			})
			if label == nil || !strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(cleanText(label)), ":"), "Genres") {
				return
			}
			genreBlock := descendant(row, func(node *html.Node) bool {
				return node.Type == html.ElementNode && (hasClass(node, "genres") || hasClass(node, "genres-content"))
			})
			if genreBlock == nil {
				return
			}
			walk(genreBlock, func(node *html.Node) {
				if node.Type != html.ElementNode || node.DataAtom != atom.A {
					return
				}
				if value := strings.TrimSpace(cleanText(node)); plausibleMangaTag(value) {
					pageTags = append(pageTags, value)
				}
			})
		})
	}
	if len(pageTags) == 0 {
		walk(info, func(node *html.Node) {
			if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasAncestorClass(node, "genres-content") {
				return
			}
			if value := strings.TrimSpace(cleanText(node)); plausibleMangaTag(value) {
				pageTags = append(pageTags, value)
			}
		})
	}
	return title, mergeTags(pageTags)
}

func mangaKatanaChapterLinks(doc *html.Node, baseURL, fallbackLanguage, mangaTitle string) []Chapter {
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		if !hasClass(node, "chapter-name") && !hasAncestorClass(node, "chapters") {
			return
		}
		href := attribute(node, "href")
		if href == "" {
			return
		}
		chapterURL, err := siteURL(baseURL, href)
		if err != nil {
			return
		}
		title := strings.TrimSpace(strings.ReplaceAll(cleanText(node), mangaTitle, ""))
		if title == "" {
			return
		}
		language := fallbackLanguage
		for parent := node.Parent; parent != nil; parent = parent.Parent {
			if parent.Type == html.ElementNode && hasClass(parent, "chapter-list-item") {
				if code := attribute(parent, "data-code"); code != "" {
					language = strings.ToLower(code)
				}
				break
			}
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: language})
	})
	return chapters
}

func mangaKatanaBatchURL(address, language string, offset int, trailingVolume string) (string, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	query.Set("lang", language)
	query.Set("offset", strconv.Itoa(offset))
	if trailingVolume != "" {
		query.Set("previous_volume", trailingVolume)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func fetchMangaKatanaBatch(ctx context.Context, client *http.Client, address, referer string) (*html.Node, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
	request.Header.Set("Accept", "text/html,*/*")
	request.Header.Set("X-Requested-With", "XMLHttpRequest")
	if referer != "" {
		request.Header.Set("Referer", referer)
	}
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("request %s returned HTTP %d", request.URL.Host, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 16<<20+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 16<<20 {
		return nil, fmt.Errorf("chapter batch from %s exceeded 16 MiB", request.URL.Host)
	}
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse chapter batch from %s: %w", request.URL.Host, err)
	}
	return doc, nil
}
