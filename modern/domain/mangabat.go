package domain

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/net/html"
)

type mangaBatChapterListResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Chapters []struct {
			Name string `json:"chapter_name"`
			Slug string `json:"chapter_slug"`
		} `json:"chapters"`
	} `json:"data"`
}

func mangaBatChapters(ctx context.Context, client *http.Client, base string, bookmark model.Bookmark) ([]Chapter, error) {
	mangaURL, err := siteURL(base, bookmark.MangaID)
	if err != nil {
		return nil, err
	}
	doc, err := fetchHTML(ctx, client, mangaURL, base)
	if err != nil {
		return nil, err
	}
	var mangaSlug, apiTemplate, chapterTemplate string
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || attribute(node, "id") != "chapter-list-container" {
			return
		}
		mangaSlug = attribute(node, "data-comic-slug")
		apiTemplate = attribute(node, "data-api-url")
		chapterTemplate = attribute(node, "data-chapter-url-template")
	})
	if mangaSlug == "" {
		parsed, parseErr := url.Parse(mangaURL)
		if parseErr == nil {
			segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
			if len(segments) >= 2 && segments[0] == "manga" {
				mangaSlug = segments[1]
			}
		}
	}
	if mangaSlug == "" || apiTemplate == "" {
		return nil, errors.New("MangaBat page did not expose its chapter-list API")
	}
	apiAddress := strings.ReplaceAll(apiTemplate, "__SLUG__", url.PathEscape(mangaSlug))
	apiAddress, err = siteURL(mangaURL, apiAddress)
	if err != nil {
		return nil, err
	}
	var response mangaBatChapterListResponse
	if err := fetchJSON(ctx, client, apiAddress, mangaURL, &response); err != nil {
		return nil, err
	}
	if !response.Success {
		return nil, errors.New("MangaBat chapter-list API returned an unsuccessful response")
	}
	if len(response.Data.Chapters) == 0 {
		return nil, errors.New("MangaBat chapter-list API returned no chapters")
	}
	if chapterTemplate == "" {
		chapterTemplate = strings.TrimRight(base, "/") + "/manga/__MANGA__/__CHAPTER__"
	}
	chapters := make([]Chapter, 0, len(response.Data.Chapters))
	for _, item := range response.Data.Chapters {
		name := strings.TrimSpace(item.Name)
		chapterSlug := strings.Trim(strings.TrimSpace(item.Slug), "/")
		if name == "" || chapterSlug == "" {
			continue
		}
		chapterURL := strings.ReplaceAll(chapterTemplate, "__MANGA__", url.PathEscape(mangaSlug))
		chapterURL = strings.ReplaceAll(chapterURL, "__CHAPTER__", url.PathEscape(chapterSlug))
		chapterURL, err = siteURL(mangaURL, chapterURL)
		if err != nil {
			continue
		}
		chapters = append(chapters, Chapter{ID: chapterURL, Title: name, Language: "en"})
	}
	if len(chapters) == 0 {
		return nil, errors.New("MangaBat chapter-list API returned no usable chapters")
	}
	title, tags := mangaMetadataFromHTML(doc, bookmark.Title)
	attachMangaMetadata(chapters, title, tags)
	return uniqueChapters(chapters), nil
}
