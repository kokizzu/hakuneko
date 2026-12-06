package domain

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
)

type sourceFallbackRoute struct {
	connectorID string
	mangaID     string
}

type sourceFallbackConnector struct {
	sourceID     string
	primary      Connector
	routes       map[string]sourceFallbackRoute
	alternatives map[string]Connector
}

func newSourceFallbackConnector(sourceID string, primary, alternative Connector, routes map[string]string) Connector {
	configuredRoutes := make(map[string]sourceFallbackRoute, len(routes))
	for mangaID, alternateMangaID := range routes {
		configuredRoutes[mangaID] = sourceFallbackRoute{connectorID: alternative.ID(), mangaID: alternateMangaID}
	}
	return newSourceFallbackConnectorWithRoutes(sourceID, primary, map[string]Connector{alternative.ID(): alternative}, configuredRoutes)
}

func newSourceFallbackConnectorWithRoutes(sourceID string, primary Connector, alternatives map[string]Connector, routes map[string]sourceFallbackRoute) Connector {
	configuredRoutes := make(map[string]sourceFallbackRoute, len(routes))
	for mangaID, route := range routes {
		configuredRoutes[mangaID] = route
	}
	configuredAlternatives := make(map[string]Connector, len(alternatives))
	for connectorID, alternative := range alternatives {
		configuredAlternatives[connectorID] = alternative
	}
	return sourceFallbackConnector{
		sourceID: sourceID, primary: primary, routes: configuredRoutes,
		alternatives: configuredAlternatives,
	}
}

func (c sourceFallbackConnector) ID() string { return c.sourceID }

func (c sourceFallbackConnector) ListChapters(ctx context.Context, client *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	route, ok := c.routes[bookmark.MangaID]
	if !ok {
		return c.primary.ListChapters(ctx, client, bookmark)
	}
	alternative, ok := c.alternatives[route.connectorID]
	if !ok {
		return nil, fmt.Errorf("fallback connector %q is not registered", route.connectorID)
	}
	alternateBookmark := bookmark
	alternateBookmark.Connector = route.connectorID
	alternateBookmark.MangaID = route.mangaID
	chapters, err := alternative.ListChapters(ctx, client, alternateBookmark)
	if err != nil {
		return nil, fmt.Errorf("%s fallback for %s: %w", route.connectorID, bookmark.MangaID, err)
	}
	for i := range chapters {
		chapters[i].ID = encodeFallbackChapterID(route.connectorID, chapters[i].ID)
		if number := fallbackChapterNumber(chapters[i].Title); number != "" {
			// Keep the key compatible with archives created by the old source.
			chapters[i].Title = "Chapter " + number
		}
	}
	return chapters, nil
}

func (c sourceFallbackConnector) ListPages(ctx context.Context, client *http.Client, chapter Chapter) ([]Page, error) {
	connectorID, chapterID, ok := decodeFallbackChapterID(chapter.ID)
	if !ok {
		return c.primary.ListPages(ctx, client, chapter)
	}
	alternative, ok := c.alternatives[connectorID]
	if !ok {
		return nil, fmt.Errorf("fallback connector %q is not registered", connectorID)
	}
	chapter.ID = chapterID
	return alternative.ListPages(ctx, client, chapter)
}

func encodeFallbackChapterID(connectorID, chapterID string) string {
	return "fallback:" + connectorID + ":" + base64.RawURLEncoding.EncodeToString([]byte(chapterID))
}

func decodeFallbackChapterID(value string) (connectorID, chapterID string, ok bool) {
	if !strings.HasPrefix(value, "fallback:") {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(value, "fallback:"), ":", 2)
	if len(parts) != 2 || parts[0] == "" {
		return "", "", false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(decoded) == 0 {
		return "", "", false
	}
	return parts[0], string(decoded), true
}

var fallbackChapterNumberPattern = regexp.MustCompile(`(?i)\bch(?:apter)?\.?\s*0*(\d+(?:\.\d+)?)\b`)

func fallbackChapterNumber(title string) string {
	match := fallbackChapterNumberPattern.FindStringSubmatch(title)
	if len(match) != 2 {
		return ""
	}
	parts := strings.SplitN(match[1], ".", 2)
	integer := strings.TrimLeft(parts[0], "0")
	if integer == "" {
		integer = "0"
	}
	if len(parts) == 1 {
		return integer
	}
	fraction := strings.TrimRight(parts[1], "0")
	if fraction == "" {
		return integer
	}
	return integer + "." + fraction
}
