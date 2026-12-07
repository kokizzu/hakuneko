package domain

import (
	"net/url"
	"sort"
	"strings"

	"golang.org/x/net/html"
)

func mangaMetadataFromHTML(doc *html.Node, fallbackTitle string) (string, []string) {
	var headingTitle, metaTitle string
	tags := make(map[string]string)
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode {
			return
		}
		if node.Data == "h1" && headingTitle == "" {
			value := strings.TrimSpace(cleanText(node))
			if value != "" && !strings.EqualFold(value, "home") {
				headingTitle = value
			}
		}
		if node.Data == "meta" {
			name := strings.ToLower(strings.TrimSpace(attribute(node, "property")))
			if name == "" {
				name = strings.ToLower(strings.TrimSpace(attribute(node, "name")))
			}
			if name == "og:title" || name == "twitter:title" {
				if metaTitle == "" {
					metaTitle = strings.TrimSpace(attribute(node, "content"))
				}
			}
		}
		if node.Data != "a" {
			return
		}
		value := strings.TrimSpace(cleanText(node))
		if !plausibleMangaTag(value) {
			return
		}
		href := strings.ToLower(attribute(node, "href"))
		parsed, _ := url.Parse(href)
		pathHasTagType := false
		if parsed != nil {
			segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
			for _, segment := range segments[:max(0, len(segments)-1)] {
				switch segment {
				case "genre", "genres", "tag", "tags", "theme", "themes", "demographic", "demographics":
					pathHasTagType = true
				}
			}
		}
		inTagBlock := hasAnyAncestorClass(node, "genres-content", "manga-genres", "genres", "genre", "manga-tags", "tags-content", "tag-list", "post-tags", "post-meta")
		if pathHasTagType || inTagBlock {
			key := strings.ToLower(value)
			tags[key] = value
		}
	})
	title := headingTitle
	if title == "" {
		title = stripSiteSuffix(metaTitle)
	}
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	values := make([]string, 0, len(tags))
	for _, tag := range tags {
		values = append(values, tag)
	}
	sort.Slice(values, func(i, j int) bool { return strings.ToLower(values[i]) < strings.ToLower(values[j]) })
	return title, values
}

func attachMangaMetadata(chapters []Chapter, title string, tags []string) {
	if strings.TrimSpace(title) == "" && len(tags) == 0 {
		return
	}
	for index := range chapters {
		chapters[index].MangaTitle = strings.TrimSpace(title)
		chapters[index].MangaTags = append([]string(nil), tags...)
	}
}

func webtoonGenreTags(doc *html.Node) []string {
	var tags []string
	walk(doc, func(node *html.Node) {
		if node.Type != html.ElementNode || !hasClass(node, "genre") || !hasAncestorClass(node, "detail_header") {
			return
		}
		if value := strings.TrimSpace(cleanText(node)); plausibleMangaTag(value) {
			tags = append(tags, value)
		}
	})
	return mergeTags(tags)
}

func mergeTags(groups ...[]string) []string {
	tags := make(map[string]string)
	for _, group := range groups {
		for _, tag := range group {
			tag = strings.TrimSpace(tag)
			if !plausibleMangaTag(tag) {
				continue
			}
			key := strings.ToLower(tag)
			if _, exists := tags[key]; !exists {
				tags[key] = tag
			}
		}
	}
	values := make([]string, 0, len(tags))
	for _, tag := range tags {
		values = append(values, tag)
	}
	sort.Slice(values, func(i, j int) bool { return strings.ToLower(values[i]) < strings.ToLower(values[j]) })
	return values
}

func stripSiteSuffix(title string) string {
	title = strings.TrimSpace(title)
	for _, separator := range []string{" | ", " — ", " - "} {
		if index := strings.LastIndex(title, separator); index > 0 {
			title = strings.TrimSpace(title[:index])
			break
		}
	}
	return title
}

func plausibleMangaTag(value string) bool {
	if value == "" || len([]rune(value)) > 100 {
		return false
	}
	switch strings.ToLower(value) {
	case "more", "all", "genres", "genre", "tags", "tag", "home":
		return false
	default:
		return true
	}
}

func hasAnyAncestorClass(node *html.Node, classes ...string) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if parent.Type != html.ElementNode {
			continue
		}
		for _, class := range classes {
			if hasClass(parent, class) {
				return true
			}
		}
	}
	return false
}
