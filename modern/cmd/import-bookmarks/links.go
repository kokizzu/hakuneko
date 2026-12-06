package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/kokizzu/hakuneko-modern/domain"
	"golang.org/x/net/html"
)

type bookmarkLinkPlan struct {
	Input            string                `json:"input"`
	Stats            bookmarkLinkPlanStats `json:"stats"`
	ByHost           []bookmarkLinkHost    `json:"byHost"`
	SupportedTitles  []bookmarkLink        `json:"supportedTitles"`
	ChapterLinks     []bookmarkLink        `json:"chapterLinks"`
	UnsupportedManga []bookmarkLink        `json:"unsupportedManga"`
}

type bookmarkLinkPlanStats struct {
	Occurrences      int `json:"occurrences"`
	UniqueURLs       int `json:"uniqueURLs"`
	SupportedTitles  int `json:"supportedTitles"`
	ChapterLinks     int `json:"chapterLinks"`
	UnsupportedManga int `json:"unsupportedManga"`
	OtherLinks       int `json:"otherLinks"`
}

type bookmarkLinkHost struct {
	Host             string `json:"host"`
	Links            int    `json:"links"`
	SupportedTitles  int    `json:"supportedTitles"`
	ChapterLinks     int    `json:"chapterLinks"`
	UnsupportedManga int    `json:"unsupportedManga"`
	OtherLinks       int    `json:"otherLinks"`
}

type bookmarkLink struct {
	Host      string `json:"host"`
	URL       string `json:"url"`
	Connector string `json:"connector,omitempty"`
	Title     string `json:"title,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

var textURLPattern = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)
var chapterURLPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)/(?:chapter|chapters|episode|episodes|read|viewer)(?:/|[-_]?\d)`),
	regexp.MustCompile(`(?i)/c\d{1,5}(?:/|$)`),
	regexp.MustCompile(`(?i)(?:^|[-_])(?:vol[_-]?\d+[_-]?)?ch(?:apter)?[_-]?\d+(?:[._/-]|$)`),
	regexp.MustCompile(`(?i)(?:^|[-_/])(?:chapter|episode)[_-]?\d+(?:[._/-]|$)`),
}

func planBookmarkLinks(input string, contents []byte) (bookmarkLinkPlan, error) {
	doc, err := html.Parse(bytes.NewReader(contents))
	if err != nil {
		return bookmarkLinkPlan{}, fmt.Errorf("parse link export HTML: %w", err)
	}

	occurrences := make([]string, 0)
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "a" {
			for _, attribute := range node.Attr {
				if strings.EqualFold(attribute.Key, "href") {
					occurrences = append(occurrences, attribute.Val)
				}
			}
		}
		if node.Type == html.TextNode {
			for _, match := range textURLPattern.FindAllString(node.Data, -1) {
				occurrences = append(occurrences, match)
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)

	unique := make(map[string]struct{}, len(occurrences))
	plan := bookmarkLinkPlan{Input: input}
	hostIndex := make(map[string]int)
	for _, occurrence := range occurrences {
		normalized, err := normalizeLink(occurrence)
		if err != nil {
			continue
		}
		if _, exists := unique[normalized]; exists {
			continue
		}
		unique[normalized] = struct{}{}
		parsed, _ := url.Parse(normalized)
		host := normalizeLinkHost(parsed.Hostname())
		link := bookmarkLink{Host: host, URL: normalized}
		bookmark, bookmarkErr := domain.BookmarkFromURL(normalized)
		mangaHost := isMangaHost(host) || bookmarkErr == nil
		if !mangaHost {
			link.Reason = "host does not appear to be a manga source"
		} else if strings.Trim(parsed.Path, "/") == "" {
			link.Reason = "source homepage, not a manga title page"
		} else if isChapterLink(parsed.Path) {
			link.Reason = "chapter URL; resolve its manga title page before importing"
			plan.ChapterLinks = append(plan.ChapterLinks, link)
		} else if bookmarkErr == nil {
			link.Connector = bookmark.Connector
			link.Title = bookmark.Title
			plan.SupportedTitles = append(plan.SupportedTitles, link)
		} else {
			link.Reason = "manga-related host has no matching Go connector"
			plan.UnsupportedManga = append(plan.UnsupportedManga, link)
		}
		index, exists := hostIndex[host]
		if !exists {
			index = len(plan.ByHost)
			hostIndex[host] = index
			plan.ByHost = append(plan.ByHost, bookmarkLinkHost{Host: host})
		}
		group := &plan.ByHost[index]
		group.Links++
		switch {
		case link.Reason == "chapter URL; resolve its manga title page before importing":
			group.ChapterLinks++
		case link.Connector != "":
			group.SupportedTitles++
		case link.Reason == "manga-related host has no matching Go connector":
			group.UnsupportedManga++
		default:
			group.OtherLinks++
		}
	}

	plan.Stats = bookmarkLinkPlanStats{
		Occurrences:      len(occurrences),
		UniqueURLs:       len(unique),
		SupportedTitles:  len(plan.SupportedTitles),
		ChapterLinks:     len(plan.ChapterLinks),
		UnsupportedManga: len(plan.UnsupportedManga),
		OtherLinks:       len(unique) - len(plan.SupportedTitles) - len(plan.ChapterLinks) - len(plan.UnsupportedManga),
	}
	sort.Slice(plan.ByHost, func(i, j int) bool { return plan.ByHost[i].Host < plan.ByHost[j].Host })
	sort.Slice(plan.SupportedTitles, func(i, j int) bool {
		if plan.SupportedTitles[i].Host != plan.SupportedTitles[j].Host {
			return plan.SupportedTitles[i].Host < plan.SupportedTitles[j].Host
		}
		return plan.SupportedTitles[i].URL < plan.SupportedTitles[j].URL
	})
	sort.Slice(plan.ChapterLinks, func(i, j int) bool {
		if plan.ChapterLinks[i].Host != plan.ChapterLinks[j].Host {
			return plan.ChapterLinks[i].Host < plan.ChapterLinks[j].Host
		}
		return plan.ChapterLinks[i].URL < plan.ChapterLinks[j].URL
	})
	sort.Slice(plan.UnsupportedManga, func(i, j int) bool {
		if plan.UnsupportedManga[i].Host != plan.UnsupportedManga[j].Host {
			return plan.UnsupportedManga[i].Host < plan.UnsupportedManga[j].Host
		}
		return plan.UnsupportedManga[i].URL < plan.UnsupportedManga[j].URL
	})
	return plan, nil
}

func normalizeLink(raw string) (string, error) {
	raw = html.UnescapeString(strings.TrimSpace(raw))
	raw = strings.TrimRight(raw, ".,;:!?)]}")
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return "", errors.New("not an absolute HTTP or HTTPS URL")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	return parsed.String(), nil
}

func normalizeLinkHost(host string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(host)), "www.")
}

func isChapterLink(path string) bool {
	for _, pattern := range chapterURLPatterns {
		if pattern.MatchString(path) {
			return true
		}
	}
	return false
}

func isMangaHost(host string) bool {
	for _, hint := range []string{"manga", "manhwa", "manhua", "bato", "hentai", "doujin", "asura", "isekaiscan", "leviatan", "webtoon"} {
		if strings.Contains(host, hint) {
			return true
		}
	}
	switch host {
	case "cocomic.co", "comicastle.org", "comicextra.com", "comiconlinefree.net", "lezhinus.com", "mangaplus.shueisha.co.jp", "mangafort.com", "mangasail.co", "mistercomic.com", "nexustoon.com", "onisaga.com", "readcomiconline.li", "readcomiconline.to", "toonily.com", "xcomic.me", "hwa.so":
		return true
	default:
		return false
	}
}

func writeBookmarkLinkPlan(path string, plan bookmarkLinkPlan) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("-plan path is required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve plan output path: %w", err)
	}
	relative, err := filepath.Rel(os.TempDir(), absolute)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return errors.New("link plan output must be a file under the system temporary directory")
	}
	file, err := os.OpenFile(absolute, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create link plan %s: %w", absolute, err)
	}
	defer file.Close()
	if err := json.NewEncoder(file).Encode(plan); err != nil {
		return fmt.Errorf("write link plan %s: %w", absolute, err)
	}
	return nil
}
