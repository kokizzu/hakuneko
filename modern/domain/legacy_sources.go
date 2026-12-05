package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type hentai2ReadConnector struct{ base string }

func (hentai2ReadConnector) ID() string { return "hentai2read" }

func (c hentai2ReadConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(c.base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, c.base)
	if err != nil {
		return nil, err
	}
	props, err := inertiaProps(doc)
	if err != nil {
		return nil, err
	}
	var result struct {
		Chapters []struct {
			Number string `json:"number"`
			Title  string `json:"title"`
			URL    string `json:"url"`
		} `json:"chapters"`
	}
	if err := json.Unmarshal(props["chapters"], &result.Chapters); err != nil {
		return nil, fmt.Errorf("decode Hentai2Read chapters: %w", err)
	}
	chapters := make([]Chapter, 0, len(result.Chapters))
	for _, item := range result.Chapters {
		if item.URL == "" {
			continue
		}
		chapterURL, err := safeRemoteURL(mangaURL, item.URL)
		if err != nil {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if item.Number != "" {
			title = "Ch. " + item.Number + " - " + title
		}
		if title != "" {
			chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: "en"})
		}
	}
	if len(chapters) == 0 {
		return nil, errors.New("Hentai2Read returned no English chapters")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return uniqueChapters(chapters), nil
}

func (c hentai2ReadConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	chapterURL, err := safeRemoteURL(c.base, chapter.ID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, chapterURL, c.base)
	if err != nil {
		return nil, err
	}
	props, err := inertiaProps(doc)
	if err != nil {
		return nil, err
	}
	imageList := props["images"]
	if len(imageList) == 0 || strings.TrimSpace(string(imageList)) == "null" || strings.TrimSpace(string(imageList)) == "[]" {
		imageList = props["avif"]
	}
	var values []json.RawMessage
	if err := json.Unmarshal(imageList, &values); err != nil {
		return nil, fmt.Errorf("decode Hentai2Read reader images: %w", err)
	}
	pages := make([]Page, 0, len(values))
	for _, value := range values {
		var imageURL string
		if json.Unmarshal(value, &imageURL) != nil {
			var item struct {
				URL string `json:"url"`
				Src string `json:"src"`
			}
			if json.Unmarshal(value, &item) == nil {
				imageURL = firstNonEmpty(item.URL, item.Src)
			}
		}
		if imageURL == "" {
			continue
		}
		absolute, err := safeRemoteURL(chapterURL, imageURL)
		if err == nil {
			pages = append(pages, Page{URL: absolute, Referer: chapterURL})
		}
	}
	if len(pages) == 0 {
		return nil, errors.New("Hentai2Read returned no reader images")
	}
	return uniquePages(pages), nil
}

func inertiaProps(doc *html.Node) (map[string]json.RawMessage, error) {
	var encoded string
	walk(doc, func(node *html.Node) {
		if encoded != "" || node.Type != html.ElementNode || node.DataAtom != atom.Script || attribute(node, "data-page") != "app" {
			return
		}
		if node.FirstChild != nil {
			encoded = strings.TrimSpace(node.FirstChild.Data)
		}
	})
	if encoded == "" {
		return nil, errors.New("Hentai2Read page has no Inertia app data")
	}
	var page struct {
		Props map[string]json.RawMessage `json:"props"`
	}
	if err := json.Unmarshal([]byte(encoded), &page); err != nil {
		return nil, fmt.Errorf("decode Hentai2Read Inertia data: %w", err)
	}
	return page.Props, nil
}

type mangaHubConnector struct {
	base    string
	apiURL  string
	cdnBase string
	path    string
	access  *mangaHubAccessState
}

type mangaHubAccessState struct {
	mu        sync.Mutex
	key       string
	expiresAt time.Time
}

func (mangaHubConnector) ID() string { return "mangakakalotfun" }

func (c mangaHubConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	slug := path.Base(strings.TrimRight(bookmark.MangaID, "/"))
	if slug == "." || slug == "/" || slug == "" {
		return nil, errors.New("MangaHub bookmark has no manga slug")
	}
	query := fmt.Sprintf(`{ manga(x: %s, slug: %s) { chapters { id, number, title, slug } } }`, mangaHubSourcePath(c.path), strconv.Quote(slug))
	data, err := c.graphQL(ctx, client, query)
	if err != nil {
		return nil, err
	}
	var response struct {
		Manga struct {
			Chapters []struct {
				ID     json.RawMessage `json:"id"`
				Number json.RawMessage `json:"number"`
				Title  string          `json:"title"`
				Slug   string          `json:"slug"`
			} `json:"chapters"`
		} `json:"manga"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("decode MangaHub chapter list: %w", err)
	}
	chapters := make([]Chapter, 0, len(response.Manga.Chapters))
	for _, item := range response.Manga.Chapters {
		number := jsonScalar(item.Number)
		if number == "" {
			number = jsonScalar(item.ID)
		}
		if number == "" {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = "Chapter " + number
		} else if !strings.Contains(strings.ToLower(title), "ch.") && !strings.Contains(strings.ToLower(title), "chapter") {
			title = "Ch. " + number + " - " + title
		}
		id, err := json.Marshal(struct {
			Slug   string `json:"slug"`
			Number string `json:"number"`
		}{Slug: slug, Number: number})
		if err == nil {
			chapters = append(chapters, Chapter{ID: string(id), Title: title, Language: "en"})
		}
	}
	if len(chapters) == 0 {
		return nil, errors.New("MangaHub returned no English chapters")
	}
	return uniqueChapters(chapters), nil
}

func (c mangaHubConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	var item struct {
		Slug   string `json:"slug"`
		Number string `json:"number"`
	}
	if err := json.Unmarshal([]byte(chapter.ID), &item); err != nil || item.Slug == "" || item.Number == "" {
		return nil, errors.New("MangaHub chapter ID is incomplete")
	}
	query := fmt.Sprintf(`{ chapter(x: %s, slug: %s, number: %s) { pages } }`, mangaHubSourcePath(c.path), strconv.Quote(item.Slug), item.Number)
	data, err := c.graphQL(ctx, client, query)
	if err != nil {
		return nil, err
	}
	var response struct {
		Chapter struct {
			Pages json.RawMessage `json:"pages"`
		} `json:"chapter"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("decode MangaHub page list: %w", err)
	}
	var encoded string
	if err := json.Unmarshal(response.Chapter.Pages, &encoded); err != nil {
		return nil, errors.New("MangaHub chapter has no page data")
	}
	var images struct {
		Items  []string `json:"i"`
		Prefix string   `json:"p"`
	}
	if err := json.Unmarshal([]byte(encoded), &images); err != nil {
		return nil, fmt.Errorf("decode MangaHub image data: %w", err)
	}
	if len(images.Items) == 0 {
		var values map[string]string
		if json.Unmarshal([]byte(encoded), &values) == nil {
			for key, value := range values {
				if key != "p" && value != "" {
					images.Items = append(images.Items, value)
				}
			}
		}
	}
	if len(images.Items) == 0 {
		return nil, errors.New("MangaHub returned an empty page list")
	}
	pages := make([]Page, 0, len(images.Items))
	for _, image := range images.Items {
		pageURL, err := safeRemoteURL(c.cdnBase, images.Prefix+image)
		if err == nil {
			pages = append(pages, Page{URL: pageURL, Referer: c.base + "/manga/" + item.Slug})
		}
	}
	return uniquePages(pages), nil
}

func (c mangaHubConnector) graphQL(ctx context.Context, client *http.Client, query string) (json.RawMessage, error) {
	access, err := c.mhubAccessKey(ctx, client)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{"operationName": nil, "query": query, "variables": map[string]any{}})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", browserUserAgent)
	request.Header.Set("Accept", "application/json, text/plain, */*")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-User-Agent", browserUserAgent)
	request.Header.Set("X-Mhub-Access", access)
	request.Header.Set("X-Origin", c.base)
	request.Header.Set("X-Referer", c.base+"/")
	request.Header.Set("Referer", c.base+"/")
	request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	request.Header.Set("Origin", c.base)
	request.Header.Set("Sec-Fetch-Dest", "empty")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	request.Header.Set("Sec-Fetch-Site", "same-site")
	if client == nil {
		client = &http.Client{}
	}
	httpResponse, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("MangaHub GraphQL request: %w", err)
	}
	defer httpResponse.Body.Close()
	responseBytes, err := io.ReadAll(io.LimitReader(httpResponse.Body, 24<<20+1))
	if err != nil {
		return nil, fmt.Errorf("read MangaHub GraphQL response: %w", err)
	}
	if len(responseBytes) > 24<<20 {
		return nil, errors.New("MangaHub GraphQL response exceeded 25165824 bytes")
	}
	if httpResponse.StatusCode < 200 || httpResponse.StatusCode >= 300 {
		message := strings.TrimSpace(string(responseBytes))
		if len(message) > 512 {
			message = message[:512]
		}
		if message != "" {
			return nil, fmt.Errorf("MangaHub GraphQL request: HTTP %d: %s", httpResponse.StatusCode, message)
		}
		return nil, fmt.Errorf("MangaHub GraphQL request: HTTP %d", httpResponse.StatusCode)
	}
	var response struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(responseBytes, &response); err != nil {
		return nil, fmt.Errorf("decode MangaHub GraphQL response: %w", err)
	}
	if len(response.Errors) > 0 {
		return nil, fmt.Errorf("MangaHub GraphQL: %s", response.Errors[0].Message)
	}
	if len(response.Data) == 0 || string(response.Data) == "null" {
		return nil, errors.New("MangaHub GraphQL returned no data")
	}
	return response.Data, nil
}

func (c mangaHubConnector) mhubAccessKey(ctx context.Context, client *http.Client) (string, error) {
	if c.access == nil {
		return "", errors.New("MangaHub access-cookie cache is not configured")
	}
	if client == nil {
		client = &http.Client{}
	}
	state := c.access
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.key != "" && time.Now().Before(state.expiresAt) {
		return state.key, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.base, "/")+"/", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", browserUserAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("fetch MangaHub access cookie: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return "", fmt.Errorf("fetch MangaHub access cookie: HTTP %d", response.StatusCode)
	}
	if _, err := io.Copy(io.Discard, io.LimitReader(response.Body, 2<<20)); err != nil {
		return "", fmt.Errorf("read MangaHub homepage: %w", err)
	}
	for _, cookie := range response.Cookies() {
		if cookie.Name != "mhub_access" || cookie.Value == "" {
			continue
		}
		state.key = cookie.Value
		state.expiresAt = time.Now().Add(10 * time.Minute)
		if cookie.MaxAge > 0 {
			cookieExpiry := time.Now().Add(time.Duration(cookie.MaxAge) * time.Second)
			if cookieExpiry.Before(state.expiresAt) {
				state.expiresAt = cookieExpiry
			}
		} else if !cookie.Expires.IsZero() && cookie.Expires.Before(state.expiresAt) {
			state.expiresAt = cookie.Expires
		}
		return state.key, nil
	}
	return "", errors.New("MangaHub homepage did not issue an mhub_access cookie")
}

func mangaHubSourcePath(value string) string {
	if value == "" {
		return "mn01"
	}
	if regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(value) {
		return value
	}
	return strconv.Quote(value)
}

func jsonScalar(value json.RawMessage) string {
	if len(value) == 0 || string(value) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(value, &text) == nil {
		return strings.TrimSpace(text)
	}
	return strings.TrimSpace(string(value))
}

type tsuminoConnector struct{ base string }

func (tsuminoConnector) ID() string { return "tsumino" }

func (c tsuminoConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	entryURL, err := siteURL(c.base, "/Book/Info/"+url.PathEscape(bookmark.MangaID))
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, entryURL, c.base)
	if err != nil {
		return nil, err
	}
	var readURL string
	walk(doc, func(node *html.Node) {
		if readURL == "" && node.Type == html.ElementNode && node.DataAtom == atom.A && attribute(node, "id") == "btnReadOnline" {
			readURL = attribute(node, "href")
		}
	})
	if readURL == "" {
		return nil, errors.New("Tsumino entry has no online reader link (captcha or sign-in may be required)")
	}
	absolute, err := safeRemoteURL(entryURL, readURL)
	if err != nil {
		return nil, err
	}
	chapters := []Chapter{{ID: absolute, Title: bookmark.Title, Language: "en"}}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func (c tsuminoConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	readerURL, err := safeRemoteURL(c.base, chapter.ID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, readerURL, c.base)
	if err != nil {
		return nil, err
	}
	var dataURL, objectURL, templateURL, chapterID string
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || attribute(node, "id") != "image-container" {
			return
		}
		dataURL = attribute(node, "data-url")
		objectURL = attribute(node, "data-obj")
		templateURL = attribute(node, "data-cdn")
		chapterID = attribute(node, "data-opt")
	})
	if chapterID == "" || dataURL == "" {
		return nil, errors.New("Tsumino reader did not expose its page loader")
	}
	decodeURI := func(value string) string {
		decoded, err := url.PathUnescape(value)
		if err != nil {
			return value
		}
		return decoded
	}
	loaderURL, err := safeRemoteURL(readerURL, decodeURI(dataURL))
	if err != nil {
		return nil, err
	}
	parsedLoader, err := url.Parse(loaderURL)
	if err != nil {
		return nil, err
	}
	query := parsedLoader.Query()
	query.Set("q", chapterID)
	parsedLoader.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedLoader.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("X-Referer", readerURL)
	request.Header.Set("Referer", readerURL)
	body, _, err := fetchRequestBytes(ctx, client, request, 8<<20)
	if err != nil {
		return nil, fmt.Errorf("Tsumino reader page list: %w", err)
	}
	var response struct {
		Total int      `json:"reader_page_total"`
		URLs  []string `json:"reader_page_urls"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("decode Tsumino page list: %w", err)
	}
	if len(response.URLs) == 0 {
		return nil, errors.New("Tsumino returned no reader page URLs")
	}
	if response.Total > 0 && response.Total < len(response.URLs) {
		response.URLs = response.URLs[:response.Total]
	}
	pages := make([]Page, 0, len(response.URLs))
	if templateURL != "" {
		template, err := safeRemoteURL(readerURL, decodeURI(templateURL))
		if err != nil {
			return nil, err
		}
		for index := range response.URLs {
			pages = append(pages, Page{URL: strings.ReplaceAll(template, "[PAGE]", strconv.Itoa(index+1)), Referer: readerURL})
		}
	} else {
		baseURL, err := safeRemoteURL(readerURL, decodeURI(objectURL))
		if err != nil {
			return nil, errors.New("Tsumino reader did not expose its image endpoint")
		}
		for _, name := range response.URLs {
			parsed, err := url.Parse(baseURL)
			if err != nil {
				continue
			}
			query := parsed.Query()
			query.Set("name", name)
			parsed.RawQuery = query.Encode()
			pages = append(pages, Page{URL: parsed.String(), Referer: readerURL})
		}
	}
	return uniquePages(pages), nil
}

type batotoConnector struct{ base string }

func (batotoConnector) ID() string { return "batoto" }

func (c batotoConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(c.base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, c.base)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasAncestorClass(node, "episode-list") || !hasAncestorClass(node, "main") {
			return
		}
		href := attribute(node, "href")
		title := cleanText(node)
		if href == "" || title == "" {
			return
		}
		chapterURL, err := safeRemoteURL(mangaURL, href)
		if err == nil {
			chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: batoLanguage(node)})
		}
	})
	if len(chapters) == 0 {
		walk(doc, func(node *html.Node) {
			if node.Type != html.ElementNode || node.DataAtom != atom.A {
				return
			}
			href := attribute(node, "href")
			parsed, err := url.Parse(href)
			if err != nil || !strings.Contains(strings.ToLower(parsed.Path), "/chapter/") {
				return
			}
			title := cleanText(node)
			if title == "" {
				return
			}
			chapterURL, err := safeRemoteURL(mangaURL, href)
			if err == nil {
				chapters = append(chapters, Chapter{ID: chapterURL, Title: title, Language: batoLanguage(node)})
			}
		})
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("Batoto page has no episode-list chapter links")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func batoLanguage(anchor *html.Node) string {
	for current, depth := anchor, 0; current != nil && depth < 5; current, depth = current.Parent, depth+1 {
		language := ""
		walk(current, func(node *html.Node) {
			if language != "" || node.Type != html.ElementNode {
				return
			}
			classText := strings.ToLower(attribute(node, "class") + " " + attribute(node, "title") + " " + attribute(node, "aria-label"))
			switch {
			case strings.Contains(classText, "flag-icon-id"), strings.Contains(classText, "lang-id"), strings.Contains(classText, "indonesian"):
				language = "id"
			case strings.Contains(classText, "flag-icon-us"), strings.Contains(classText, "flag-icon-gb"), strings.Contains(classText, "lang-en"), strings.Contains(classText, "english"):
				language = "en"
			case strings.Contains(classText, "flag-icon-jp"), strings.Contains(classText, "lang-ja"), strings.Contains(classText, "japanese"):
				language = "ja"
			}
		})
		if language != "" {
			return language
		}
	}
	text := strings.ToLower(cleanText(anchor))
	if strings.Contains(text, "indonesian") || regexp.MustCompile(`(?i)(?:\[|\()\s*id\s*(?:\]|\))`).MatchString(text) {
		return "id"
	}
	if strings.Contains(text, "japanese") || regexp.MustCompile(`(?i)(?:\[|\()\s*ja\s*(?:\]|\))`).MatchString(text) {
		return "ja"
	}
	return "en"
}

func (c batotoConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	chapterURL, err := safeRemoteURL(c.base, chapter.ID)
	if err != nil {
		return nil, err
	}
	body, err := fetchBytes(ctx, client, chapterURL, chapterURL, 24<<20)
	if err != nil {
		return nil, err
	}
	pages, err := batotoPagesFromScripts(string(body), chapterURL)
	if err != nil {
		return nil, err
	}
	if len(pages) > 0 {
		return uniquePages(pages), nil
	}
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.Img || !(hasAncestorID(node, "readerarea") || hasAncestorID(node, "reader-area") || hasAncestorClass(node, "reader-area")) {
			return
		}
		if src := firstAttribute(node, "data-src", "data-lazy-src", "src"); src != "" {
			if absolute, err := safeRemoteURL(chapterURL, src); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: chapterURL})
			}
		}
	})
	if len(pages) == 0 {
		return nil, errors.New("Batoto reader has no app.items image list or reader images")
	}
	return uniquePages(pages), nil
}

func batotoPagesFromScripts(source, referer string) ([]Page, error) {
	for _, token := range []string{"app.items", `"items"`, "items:"} {
		encoded, ok := extractJSONArrayAfter(source, token)
		if !ok {
			continue
		}
		var items []struct {
			Src  string `json:"src"`
			ISrc string `json:"isrc"`
			URL  string `json:"url"`
		}
		if err := json.Unmarshal([]byte(encoded), &items); err != nil {
			continue
		}
		pages := make([]Page, 0, len(items))
		for _, item := range items {
			imageURL := firstNonEmpty(item.Src, item.ISrc, item.URL)
			if absolute, err := safeRemoteURL(referer, imageURL); err == nil {
				pages = append(pages, Page{URL: absolute, Referer: referer})
			}
		}
		if len(pages) > 0 {
			return pages, nil
		}
	}
	return nil, nil
}

func extractJSONArrayAfter(source, token string) (string, bool) {
	start := strings.Index(source, token)
	if start < 0 {
		return "", false
	}
	start += len(token)
	for start < len(source) && source[start] != '[' {
		if source[start] == ';' || source[start] == '\n' || source[start] == '}' {
			return "", false
		}
		start++
	}
	if start >= len(source) {
		return "", false
	}
	depth, quoted, escaped := 0, false, false
	for end := start; end < len(source); end++ {
		current := source[end]
		if quoted {
			if escaped {
				escaped = false
			} else if current == '\\' {
				escaped = true
			} else if current == '"' {
				quoted = false
			}
			continue
		}
		if current == '"' {
			quoted = true
			continue
		}
		if current == '[' {
			depth++
		} else if current == ']' {
			depth--
			if depth == 0 {
				return source[start : end+1], true
			}
		}
	}
	return "", false
}

func fetchRequestBytes(ctx context.Context, client *http.Client, request *http.Request, maxSize int64) ([]byte, []*http.Cookie, error) {
	if request.Header.Get("User-Agent") == "" {
		request.Header.Set("User-Agent", browserUserAgent)
	}
	if request.Header.Get("Accept") == "" {
		request.Header.Set("Accept", "*/*")
	}
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, nil, fmt.Errorf("request %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, response.Cookies(), fmt.Errorf("request %s returned HTTP %d", request.URL.Host, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSize+1))
	if err != nil {
		return nil, response.Cookies(), err
	}
	if int64(len(body)) > maxSize {
		return nil, response.Cookies(), fmt.Errorf("response from %s exceeded %d bytes", request.URL.Host, maxSize)
	}
	return body, response.Cookies(), nil
}

func safeRemoteURL(base, reference string) (string, error) {
	absolute, err := siteURL(base, reference)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(absolute)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return "", errors.New("source returned an invalid image or chapter URL")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New("source returned a non-HTTP URL")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
		return "", errors.New("source returned a local-network URL")
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return "", errors.New("source returned a private IP URL")
	}
	return parsed.String(), nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

const browserUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36"

var _ Connector = hentai2ReadConnector{}
var _ Connector = mangaHubConnector{}
var _ Connector = tsuminoConnector{}
var _ Connector = batotoConnector{}
