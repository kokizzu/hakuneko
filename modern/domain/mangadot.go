package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	mangaDotMangaPathPattern   = regexp.MustCompile(`^/manga/[1-9][0-9]*/?$`)
	mangaDotChapterPathPattern = regexp.MustCompile(`^/chapter/[1-9][0-9]*/?$`)
	mangaDotChapterNumber      = regexp.MustCompile(`(?i)\bch(?:apter)?\.?\s*([0-9]+(?:\.[0-9]+)*(?:[a-z])?)\b`)
	mangaDotEnglishLabel       = regexp.MustCompile(`(?i)(^|[^a-z])english($|[^a-z])`)
	mangaDotImagePathPattern   = regexp.MustCompile(`(?i)/chapters/[a-z0-9_./%-]+\.(?:webp|png|jpe?g|gif)`)
	mangaDotImageNumber        = regexp.MustCompile(`^[0-9]+$`)
)

func mangaDotChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	mangaURI, err := mangaDotPageURL(base, mangaURL, mangaDotMangaPathPattern)
	if err != nil {
		return nil, err
	}
	mangaURL = mangaURI.String()

	doc, err := fetchHTML(ctx, client, mangaURL, base)
	if err != nil {
		return nil, err
	}
	title, tags := mangaDotMetadata(doc, bookmark.Title)
	chapters, apiErr := mangaDotAPIChapters(ctx, client, mangaURI, mangaURL)
	if apiErr == nil && len(chapters) > 0 {
		attachMangaMetadata(chapters, title, tags)
		return chapters, nil
	}
	chapters = mangaDotHTMLChapters(doc, mangaURL, base)
	if len(chapters) == 0 && apiErr != nil {
		return nil, apiErr
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("MangaDot manga has no English chapter links")
	}
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

type mangaDotChapterRecord struct {
	ID            int64           `json:"id"`
	ChapterNumber json.RawMessage `json:"chapter_number"`
	ChapterTitle  string          `json:"chapter_title"`
	Language      string          `json:"language"`
	Source        string          `json:"source"`
}

func mangaDotAPIChapters(ctx context.Context, client *http.Client, mangaURI *url.URL, referer string) ([]Chapter, error) {
	apiURI := *mangaURI
	apiURI.Path = path.Join("/api/manga", path.Base(mangaURI.Path), "chapters", "list")
	query := apiURI.Query()
	query.Set("lang", "en")
	apiURI.RawQuery = query.Encode()

	var records []mangaDotChapterRecord
	if err := fetchJSON(ctx, client, apiURI.String(), referer, &records); err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0, len(records))
	for _, record := range records {
		if record.ID <= 0 || !mangaDotEnglishLanguage(record.Language) {
			continue
		}
		title := strings.TrimSpace(record.ChapterTitle)
		if title == "" {
			chapterNumber := mangaDotChapterNumberText(record.ChapterNumber)
			if chapterNumber == "" {
				continue
			}
			title = "Chapter " + chapterNumber
		}
		source := strings.TrimSpace(record.Source)
		if source == "" {
			source = "user"
		}
		chapterURI := *mangaURI
		chapterURI.Path = path.Join("/chapter", strconv.FormatInt(record.ID, 10))
		chapterURI.RawQuery = url.Values{"source": []string{source}}.Encode()
		chapterURI.Fragment = ""
		chapters = append(chapters, Chapter{
			ID:       chapterURI.String(),
			Title:    title,
			Number:   mangaDotChapterNumberText(record.ChapterNumber),
			Language: "en",
		})
	}
	return uniqueMangaDotChapterTitles(chapters), nil
}

func uniqueMangaDotChapterTitles(items []Chapter) []Chapter {
	seen := make(map[string]struct{}, len(items))
	result := make([]Chapter, 0, len(items))
	for _, item := range items {
		key := ChapterTitleKey(item.Title, item.Language)
		if key == "" {
			key = item.ID + "\x00" + item.Language
		}
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, item)
	}
	return result
}

func mangaDotChapterNumberText(raw json.RawMessage) string {
	value := strings.TrimSpace(string(raw))
	if value == "" || value == "null" {
		return ""
	}
	var quoted string
	if err := json.Unmarshal(raw, &quoted); err == nil {
		return strings.TrimSpace(quoted)
	}
	return value
}

func mangaDotEnglishLanguage(language string) bool {
	language = strings.ToLower(strings.TrimSpace(language))
	return language == "en" || strings.HasPrefix(language, "en-")
}

func mangaDotHTMLChapters(doc *html.Node, mangaURL, base string) []Chapter {
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A {
			return
		}
		label := attribute(node, "aria-label")
		if !mangaDotEnglishChapter(node, label) {
			return
		}
		match := mangaDotChapterNumber.FindStringSubmatch(label)
		if len(match) != 2 {
			match = mangaDotChapterNumber.FindStringSubmatch(cleanText(node))
		}
		if len(match) != 2 {
			return
		}
		chapterURL, err := siteURL(mangaURL, attribute(node, "href"))
		if err != nil {
			return
		}
		chapterURI, err := mangaDotPageURL(base, chapterURL, mangaDotChapterPathPattern)
		if err != nil {
			return
		}
		chapterURI.Fragment = ""
		chapters = append(chapters, Chapter{
			ID:       chapterURI.String(),
			Title:    "Chapter " + match[1],
			Language: "en",
		})
	})
	return chapters
}

func mangaDotPages(ctx context.Context, client *http.Client, base, chapterURL string) ([]Page, error) {
	chapterURI, err := mangaDotPageURL(base, chapterURL, mangaDotChapterPathPattern)
	if err != nil {
		return nil, err
	}
	chapterURL = chapterURI.String()
	doc, err := fetchHTML(ctx, client, chapterURL, base)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0)
	var scripts strings.Builder
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode {
			return
		}
		if node.DataAtom == atom.Script {
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				if child.Type == html.TextNode {
					scripts.WriteString(child.Data)
					scripts.WriteByte('\n')
				}
			}
			return
		}
		if node.DataAtom != atom.Img || !hasClass(node, "reader-fp-img") {
			return
		}
		if src := firstAttribute(node, "data-src", "data-url", "src", "srcset"); isUsablePageSource(src) {
			if absolute, err := siteURL(chapterURL, src); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: chapterURL})
			}
		}
	})
	for _, imagePath := range mangaDotImagePathPattern.FindAllString(scripts.String(), -1) {
		if absolute, err := siteURL(chapterURL, imagePath); err == nil {
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
		}
	}
	pages = uniquePages(pages)
	if len(pages) == 0 {
		return nil, errors.New("MangaDot chapter has no reader images")
	}
	sortMangaDotPages(pages)
	return pages, nil
}

func sortMangaDotPages(pages []Page) {
	type pageOrder struct {
		directory string
		number    int
		page      Page
	}
	orders := make([]pageOrder, len(pages))
	if len(pages) == 0 {
		return
	}
	for index, page := range pages {
		parsed, err := url.Parse(page.URL)
		if err != nil {
			return
		}
		filename := strings.TrimSuffix(path.Base(parsed.Path), path.Ext(parsed.Path))
		if !mangaDotImageNumber.MatchString(filename) {
			return
		}
		number, err := strconv.Atoi(filename)
		if err != nil {
			return
		}
		orders[index] = pageOrder{directory: path.Dir(parsed.Path), number: number, page: page}
		if index > 0 && orders[index].directory != orders[0].directory {
			return
		}
	}
	sort.SliceStable(orders, func(left, right int) bool {
		return orders[left].number < orders[right].number
	})
	for index, order := range orders {
		pages[index] = order.page
	}
}

func mangaDotPageURL(base, rawURL string, pathPattern *regexp.Regexp) (*url.URL, error) {
	baseURL, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	pageURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if !pageURL.IsAbs() {
		pageURL = baseURL.ResolveReference(pageURL)
	}
	if pageURL.Scheme != "https" && pageURL.Scheme != "http" {
		return nil, errors.New("MangaDot URL must use HTTP or HTTPS")
	}
	if normalizeSourceHost(pageURL.Hostname()) != normalizeSourceHost(baseURL.Hostname()) {
		return nil, errors.New("MangaDot URL points to a different host")
	}
	if !pathPattern.MatchString(pageURL.Path) {
		return nil, errors.New("MangaDot URL has an unsupported page path")
	}
	return pageURL, nil
}

func mangaDotEnglishChapter(node *html.Node, label string) bool {
	for _, key := range []string{"lang", "data-language", "data-lang"} {
		if strings.EqualFold(strings.TrimSpace(attribute(node, key)), "en") {
			return true
		}
	}
	return mangaDotEnglishLabel.MatchString(label)
}

func mangaDotMetadata(doc *html.Node, fallbackTitle string) (string, []string) {
	title, tags := mangaMetadataFromHTML(doc, fallbackTitle)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode {
			return
		}
		if node.DataAtom == atom.Meta {
			key := strings.ToLower(strings.TrimSpace(attribute(node, "property")))
			if key == "" {
				key = strings.ToLower(strings.TrimSpace(attribute(node, "name")))
			}
			if key == "og:title" || key == "twitter:title" {
				if primaryTitle := stripSiteSuffix(attribute(node, "content")); primaryTitle != "" {
					title = primaryTitle
				}
			}
			return
		}
		if node.DataAtom != atom.A {
			return
		}
		value := strings.TrimSpace(cleanText(node))
		if !plausibleMangaTag(value) {
			return
		}
		href, err := url.Parse(attribute(node, "href"))
		if err != nil {
			return
		}
		if href.IsAbs() && normalizeSourceHost(href.Hostname()) != "mangadot.net" {
			return
		}
		query := href.Query()
		for _, key := range []string{"genre", "tag", "theme", "demographic"} {
			for _, listed := range query[key] {
				if strings.EqualFold(strings.TrimSpace(listed), value) {
					tags = append(tags, value)
				}
			}
		}
	})
	return title, mergeTags(tags)
}
