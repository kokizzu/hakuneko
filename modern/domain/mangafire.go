package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type mangaFireConnector struct {
	base string
}

func (mangaFireConnector) ID() string { return "mangafire" }

func mangaFireMangaID(mangaURL string) (string, error) {
	parsed, err := url.Parse(mangaURL)
	if err != nil {
		return "", err
	}
	name := path.Base(parsed.Path)
	pagePath := strings.TrimRight(parsed.Path, "/")
	if strings.HasPrefix(pagePath, "/title/") || strings.HasPrefix(pagePath, "/manga/") {
		if id, _, found := strings.Cut(name, "-"); found && len(id) == 4 && isMangaFireID(id) {
			return id, nil
		}
	}
	dot := strings.LastIndexByte(name, '.')
	if dot > 0 && dot < len(name)-1 {
		return name[dot+1:], nil
	}
	return "", fmt.Errorf("MangaFire manga URL has no slug id: %s", mangaURL)
}

func isMangaFireID(value string) bool {
	for _, char := range value {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') {
			return false
		}
	}
	return value != ""
}

func (c mangaFireConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(c.base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	mangaID, err := mangaFireMangaID(mangaURL)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, c.base)
	if err != nil {
		return nil, err
	}
	languages := make([]string, 0, 2)
	seenLanguages := make(map[string]struct{})
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || node.DataAtom != atom.A || !hasAncestorClass(node, "dropdown-menu") || !hasAncestorClass(node, "m-list") {
			return
		}
		language := strings.ToLower(attribute(node, "data-code"))
		if language != "en" && language != "id" {
			return
		}
		if _, found := seenLanguages[language]; found {
			return
		}
		seenLanguages[language] = struct{}{}
		languages = append(languages, language)
	})
	if len(languages) == 0 {
		return nil, errors.New("MangaFire page lists no English or Indonesian chapter language")
	}

	chapters := make([]Chapter, 0)
	for _, language := range languages {
		for _, itemType := range []string{"chapter", "volume"} {
			endpoint := fmt.Sprintf("/ajax/read/%s/%s/%s", url.PathEscape(mangaID), itemType, url.PathEscape(language))
			endpointURL, urlErr := siteURL(c.base, endpoint)
			if urlErr != nil {
				return nil, urlErr
			}
			var response struct {
				Result struct {
					HTML string `json:"html"`
				} `json:"result"`
			}
			if err := fetchJSON(ctx, client, endpointURL, mangaURL, &response); err != nil {
				return nil, fmt.Errorf("MangaFire %s %s chapters: %w", language, itemType, err)
			}
			chapterDoc, parseErr := html.Parse(strings.NewReader(response.Result.HTML))
			if parseErr != nil {
				return nil, parseErr
			}
			walk(chapterDoc, func(node *html.Node) {
				if node.Type != html.ElementNode || node.DataAtom != atom.A {
					return
				}
				href := attribute(node, "href")
				chapterURI, parseErr := url.Parse(href)
				if parseErr != nil || !strings.Contains(chapterURI.Path, "/"+itemType+"-") {
					return
				}
				itemID := attribute(node, "data-id")
				title := cleanText(node)
				if itemID == "" || title == "" {
					return
				}
				id, marshalErr := json.Marshal(struct {
					ItemID   string `json:"itemid"`
					ItemType string `json:"itemtype"`
				}{ItemID: itemID, ItemType: itemType})
				if marshalErr == nil {
					chapters = append(chapters, Chapter{ID: string(id), Title: title, Language: language})
				}
			})
		}
	}
	chapters = uniqueChapters(chapters)
	if len(chapters) == 0 {
		return nil, errors.New("MangaFire returned no English or Indonesian chapter links")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return chapters, nil
}

func (c mangaFireConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	var item struct {
		ItemID   string `json:"itemid"`
		ItemType string `json:"itemtype"`
	}
	if err := json.Unmarshal([]byte(chapter.ID), &item); err != nil {
		return nil, fmt.Errorf("decode MangaFire chapter id: %w", err)
	}
	if item.ItemID == "" || (item.ItemType != "chapter" && item.ItemType != "volume") {
		return nil, errors.New("MangaFire chapter id is incomplete")
	}
	endpoint, err := siteURL(c.base, fmt.Sprintf("/ajax/read/%s/%s", item.ItemType, url.PathEscape(item.ItemID)))
	if err != nil {
		return nil, err
	}
	var response struct {
		Result struct {
			Images [][]json.RawMessage `json:"images"`
		} `json:"result"`
	}
	if err := fetchJSON(ctx, client, endpoint, c.base, &response); err != nil {
		return nil, fmt.Errorf("MangaFire page list: %w", err)
	}
	pages := make([]Page, 0, len(response.Result.Images))
	for _, image := range response.Result.Images {
		if len(image) == 0 {
			continue
		}
		var source string
		if err := json.Unmarshal(image[0], &source); err != nil || source == "" {
			continue
		}
		pageURL, err := siteURL(c.base, source)
		if err != nil {
			continue
		}
		scramble := 0
		if len(image) > 2 {
			var value float64
			if json.Unmarshal(image[2], &value) == nil && value >= 1 {
				scramble = int(value)
			}
		}
		pages = append(pages, Page{URL: pageURL, Referer: c.base, Scramble: scramble})
	}
	if len(pages) == 0 {
		return nil, errors.New("MangaFire returned no page images")
	}
	return uniquePages(pages), nil
}

func reverseMangaFireImage(encoded []byte, scramble int) ([]byte, error) {
	if scramble < 1 {
		return encoded, nil
	}
	source, _, err := image.Decode(bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode scrambled MangaFire image: %w", err)
	}
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width < 1 || height < 1 {
		return nil, errors.New("MangaFire image has empty dimensions")
	}
	tileWidth := min(200, (width+4)/5)
	tileHeight := min(200, (height+4)/5)
	columns := (width + tileWidth - 1) / tileWidth
	rows := (height + tileHeight - 1) / tileHeight
	lastColumn, lastRow := columns-1, rows-1
	output := image.NewRGBA(image.Rect(0, 0, width, height))
	for row := 0; row < rows; row++ {
		sourceRow := row
		if row < lastRow {
			sourceRow = (lastRow - row + scramble) % lastRow
		}
		for column := 0; column < columns; column++ {
			sourceColumn := column
			if column < lastColumn {
				sourceColumn = (lastColumn - column + scramble) % lastColumn
			}
			left, top := column*tileWidth, row*tileHeight
			right, bottom := min(left+tileWidth, width), min(top+tileHeight, height)
			sourceLeft, sourceTop := sourceColumn*tileWidth, sourceRow*tileHeight
			rect := image.Rect(left, top, right, bottom)
			draw.Draw(output, rect, source, image.Pt(bounds.Min.X+sourceLeft, bounds.Min.Y+sourceTop), draw.Src)
		}
	}
	var result bytes.Buffer
	if err := png.Encode(&result, output); err != nil {
		return nil, fmt.Errorf("encode unscrambled MangaFire image: %w", err)
	}
	return result.Bytes(), nil
}

func writeMangaFireImage(entry io.Writer, responseBody io.Reader, scramble int) (int, error) {
	data, err := io.ReadAll(io.LimitReader(responseBody, 80<<20+1))
	if err != nil {
		return 0, err
	}
	if len(data) > 80<<20 {
		return 0, errors.New("image exceeded 80 MiB")
	}
	if scramble > 0 {
		data, err = reverseMangaFireImage(data, scramble)
		if err != nil {
			return 0, err
		}
	}
	if len(data) > 80<<20 {
		return 0, errors.New("decoded image exceeded 80 MiB")
	}
	written, err := entry.Write(data)
	return written, err
}

func mangaFireImageName(index int, page Page, contentType string) string {
	if page.Scramble > 0 {
		return fmt.Sprintf("%04d.png", index+1)
	}
	return fmt.Sprintf("%04d%s", index+1, pageExtension(page.URL, contentType))
}

var _ Connector = mangaFireConnector{}
