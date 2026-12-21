package domain

import (
	"errors"
	"net/url"
	"path"
	"reflect"
	"sort"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
)

type SourceDescriptor struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	Language   string   `json:"language"`
	Tags       []string `json:"tags"`
	Searchable bool     `json:"searchable"`
}

func AvailableSources() []SourceDescriptor {
	connectors := NewConnectors()
	sources := make([]SourceDescriptor, 0, len(connectors))
	for id, connector := range connectors {
		baseURL, language := connectorSourceMetadata(connector)
		source := SourceDescriptor{
			ID:         id,
			Name:       sourceDisplayName(id),
			URL:        baseURL,
			Language:   language,
			Tags:       []string{"website", "manga"},
			Searchable: supportsCatalogSearch(connector),
		}
		if language != "" && language != "multi" {
			source.Tags = append(source.Tags, language)
		} else {
			source.Tags = append(source.Tags, "multi-language")
		}
		sources = append(sources, source)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].ID < sources[j].ID })
	return sources
}

func connectorSourceMetadata(connector Connector) (baseURL, language string) {
	language = "multi"
	if source, ok := connector.(sourceFallbackConnector); ok {
		return connectorSourceMetadata(source.primary)
	}
	if source, ok := connector.(siteConnector); ok {
		return source.base, normalizedLanguage(source.defaultLanguage)
	}
	if _, ok := connector.(mangaDexConnector); ok {
		return "https://mangadex.org", "multi"
	}
	if _, ok := connector.(comicKConnector); ok {
		return "https://comick.dev", "multi"
	}
	if source, ok := connector.(arcticColdWarConnector); ok {
		return source.base, "en"
	}
	if source, ok := connector.(yskComicsConnector); ok {
		return source.siteBase, "en"
	}
	if source, ok := connector.(comizyConnector); ok {
		return source.base, "en"
	}
	if _, ok := connector.(mangaHubConnector); ok {
		return "https://mangahub.io", "multi"
	}
	value := reflect.ValueOf(connector)
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.IsValid() && value.Kind() == reflect.Struct {
		field := value.FieldByName("base")
		if field.IsValid() && field.Kind() == reflect.String {
			baseURL = field.String()
		}
	}
	return baseURL, language
}

func normalizedLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "en", "english":
		return "en"
	case "id", "indonesian":
		return "id"
	default:
		return "multi"
	}
}

func sourceDisplayName(id string) string {
	switch id {
	case "mangadex":
		return "MangaDex"
	case "mangafire":
		return "MangaFire"
	case "mangadot":
		return "MangaDot"
	case "mangauno":
		return "MangaUno"
	case "zazamanga":
		return "ZazaManga"
	case "asurascans":
		return "Asura Scans"
	case "xcomic":
		return "XComic"
	case "mangabuddy":
		return "MangaBuddy"
	case "mangak":
		return "MangaK"
	case "komascans":
		return "KOMA Scans"
	case "komikcast":
		return "KomikCast"
	case "mangahere":
		return "MangaHere"
	case "mangapill":
		return "MangaPill"
	case "mangakakalot":
		return "MangaKakalot"
	case "mangakakalotfun":
		return "MangaKakalot Fun"
	case "comick":
		return "Comick"
	case "webtoon":
		return "WEBTOON"
	case "xcomicme":
		return "XComic.me"
	case "xoxocomic":
		return "Xoxocomic"
	case "ocecomic":
		return "OceComic"
	case "nhentai":
		return "nHentai"
	case "nexustoon":
		return "NexusToon"
	case "roliascan":
		return "RoliaScan"
	case "r34porn":
		return "R34Porn"
	case "lonerlife":
		return "Loner Life Mirror"
	case "dynasty":
		return "Dynasty Reader"
	case "arcticcoldwar":
		return "Arctic Cold War"
	case "yskcomics":
		return "YSK Comics"
	default:
		if id == "" {
			return "Unknown source"
		}
		return strings.ToUpper(id[:1]) + id[1:]
	}
}

func BookmarkFromURL(raw string) (model.Bookmark, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return model.Bookmark{}, errors.New("manga URL is invalid")
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" || parsed.User != nil {
		return model.Bookmark{}, errors.New("manga URL must be an HTTP or HTTPS page URL")
	}
	host := normalizeSourceHost(parsed.Hostname())
	for _, source := range AvailableSources() {
		base, err := url.Parse(source.URL)
		if err != nil || base.Hostname() == "" || !sourceHostMatches(source.ID, base.Hostname(), host) {
			continue
		}
		if strings.Trim(parsed.Path, "/") == "" {
			return model.Bookmark{}, errors.New("manga URL must point to a title page, not a source homepage")
		}
		if source.ID == "roliascan" {
			mangaPath, ok := roliaScanMangaPath(parsed.Path)
			if !ok {
				continue
			}
			parsed.Path = mangaPath
			parsed.RawPath = ""
			parsed.RawQuery = ""
		}
		title := titleFromMangaURL(parsed)
		if source.ID == "komikcast" {
			if comic := parsed.Query().Get("comic"); comic != "" {
				title = strings.ReplaceAll(strings.ReplaceAll(comic, "-", " "), "_", " ")
			} else if !strings.HasPrefix(strings.ToLower(parsed.Path), "/komik/") {
				continue
			}
		} else if source.ID == "asurascans" {
			title = trimAsuraSlugSuffix(title)
		} else if source.ID == "lonerlife" {
			if _, ok := comicEaselSeriesSlug(parsed.Path); !ok {
				continue
			}
			title = "Loner Life in Another World"
		} else if source.ID == "mangauno" {
			if _, slugErr := mangaUnoSlug(parsed.String()); slugErr != nil {
				continue
			}
			title = strings.ReplaceAll(strings.TrimPrefix(parsed.Path, "/m/"), "-", " ")
			parsed.RawQuery = ""
		} else if source.ID == "mangak" {
			title = mangakTitleFromURL(parsed)
			if title == "" {
				continue
			}
		} else if source.ID == "webtoon" {
			title = webtoonTitleFromURL(parsed)
		} else if source.ID == "nhentai" {
			if galleryID, idErr := nhentaiGalleryID(parsed.String()); idErr == nil {
				title = "nHentai gallery " + galleryID
			}
		} else if source.ID == "nexustoon" {
			title = strings.Title(title)
		} else if source.ID == "comick" {
			slug, ok := comicKMangaSlug(parsed.Path)
			if !ok {
				continue
			}
			title = strings.ReplaceAll(strings.ReplaceAll(slug, "-", " "), "_", " ")
		} else if source.ID == "comizy" {
			seriesPath, slug, ok := comizySeriesPath(parsed.Path)
			if !ok {
				continue
			}
			parsed.Scheme = "https"
			parsed.Host = "comizy.io"
			parsed.Path = seriesPath
			parsed.RawPath = ""
			parsed.RawQuery = ""
			title = strings.ReplaceAll(slug, "-", " ")
		} else if source.ID == "arcticcoldwar" {
			if _, _, ok := arcticColdWarChapterParts(strings.TrimSpace(titleFromMangaURL(parsed))); !ok {
				continue
			}
			title = "Arctic Cold War"
			parsed.Scheme = "https"
			parsed.Host = "arcticcoldwar.com"
			parsed.Path = "/"
			parsed.RawPath = ""
			parsed.RawQuery = ""
		} else if source.ID == "dynasty" {
			if !dynastySeriesPathPattern.MatchString(parsed.Path) {
				continue
			}
			parsed.RawQuery = ""
			title = strings.Title(strings.ReplaceAll(path.Base(parsed.Path), "_", " "))
		} else if source.ID == "yskcomics" {
			slug, slugErr := yskMangaSlug(parsed.String(), source.URL)
			if slugErr != nil {
				continue
			}
			parsed.Scheme = "https"
			parsed.Host = "www.ysk-comics.com"
			parsed.Path = "/en/comic/" + slug
			parsed.RawPath = ""
			parsed.RawQuery = ""
			title = yskTitleFromSlug(slug)
		}
		if title == "" {
			return model.Bookmark{}, errors.New("manga URL does not contain a title")
		}
		parsed.Fragment = ""
		canonicalizeSourceAlias(source.ID, base, parsed)
		mangaID := parsed.String()
		if source.ID == "mangadex" {
			if canonicalID, ok := canonicalMangaDexID(parsed); ok {
				mangaID = canonicalID
			}
		} else if source.ID == "mangahere" {
			mangaID = canonicalMangaHereID(parsed)
		} else if source.ID == "comick" {
			mangaID, _ = comicKMangaSlug(parsed.Path)
			if hid := strings.TrimSpace(parsed.Query().Get("hid")); hid != "" {
				mangaID = hid
			}
		}
		return model.Bookmark{
			Connector:     source.ID,
			ConnectorName: source.Name,
			MangaID:       mangaID,
			Title:         title,
		}, nil
	}
	return model.Bookmark{}, errors.New("no Go connector is registered for this manga URL")
}

func canonicalMangaDexID(parsed *url.URL) (string, bool) {
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) < 2 || !strings.EqualFold(segments[0], "title") {
		return "", false
	}
	id, err := url.PathUnescape(segments[1])
	if err != nil || strings.TrimSpace(id) == "" {
		return "", false
	}
	canonical := *parsed
	canonical.Scheme = "https"
	canonical.Host = "mangadex.org"
	canonical.Path = "/title/" + strings.ToLower(strings.TrimSpace(id))
	canonical.RawPath = ""
	canonical.RawQuery = ""
	canonical.ForceQuery = false
	canonical.Fragment = ""
	return canonical.String(), true
}

func canonicalMangaHereID(parsed *url.URL) string {
	mangaID := path.Clean(parsed.EscapedPath())
	if !strings.HasPrefix(mangaID, "/") {
		mangaID = "/" + mangaID
	}
	if !strings.HasSuffix(mangaID, "/") {
		mangaID += "/"
	}
	return mangaID
}

func normalizeSourceHost(host string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(host)), "www.")
}

func sourceHostMatches(sourceID, canonicalHost, requestedHost string) bool {
	canonicalHost = normalizeSourceHost(canonicalHost)
	requestedHost = normalizeSourceHost(requestedHost)
	if canonicalHost == requestedHost {
		return true
	}
	if sourceID == "asurascans" {
		switch requestedHost {
		case "asuracomic.net", "asuratoon.com":
			return true
		}
	}
	if sourceID == "komikindo" && requestedHost == "komiksin.id" {
		return true
	}
	if sourceID == "komiku" && requestedHost == "komiku.org" {
		return true
	}
	if sourceID == "komikindoid" && requestedHost == "komikindo.ch" {
		return true
	}
	if sourceID == "komikcast" && (requestedHost == "komikcast.cz" || requestedHost == "komikcast.mom") {
		return true
	}
	if sourceID == "mangadot" && requestedHost == "mangadot.to" {
		return true
	}
	if sourceID == "comick" && (requestedHost == "comick.dev" || requestedHost == "comick.io") {
		return true
	}
	switch sourceID {
	case "isekaiscan":
		return requestedHost == "isekaiscan.com"
	case "manganel":
		return requestedHost == "manganelo.com" || requestedHost == "readmanganato.com"
	case "mangakakalot":
		return requestedHost == "mangakakalots.com"
	case "mangakatana":
		return requestedHost == "mangakatana.com" || requestedHost == "mangakatana.live" || requestedHost == "mangakatana.one"
	case "webtoon":
		switch requestedHost {
		case "usw.webtoons.com", "usw-m.webtoons.com", "m.webtoons.com":
			return true
		}
	}
	return false
}

func canonicalizeSourceAlias(sourceID string, base, requested *url.URL) {
	host := normalizeSourceHost(requested.Hostname())
	canonicalize := false
	switch sourceID {
	case "komiku":
		canonicalize = host == "komiku.org"
	case "komikindoid":
		canonicalize = host == "komikindo.ch"
	case "isekaiscan":
		canonicalize = host == "isekaiscan.com"
	case "manganel":
		canonicalize = host == "manganelo.com" || host == "readmanganato.com"
	case "roliascan":
		canonicalize = host == "roliascan.com"
	case "mangakakalot":
		canonicalize = host == "mangakakalots.com"
	case "mangapill":
		canonicalize = strings.HasPrefix(strings.ToLower(requested.Hostname()), "www.")
	case "webtoon":
		canonicalize = host == "usw.webtoons.com" || host == "usw-m.webtoons.com" || host == "m.webtoons.com"
	case "mangadot":
		canonicalize = host == "mangadot.to" || strings.HasPrefix(strings.ToLower(requested.Hostname()), "www.")
	case "comick":
		canonicalize = host == "comick.io"
	case "mangadex":
		canonicalize = host == "mangadex.org"
	}
	if canonicalize {
		requested.Scheme = base.Scheme
		requested.Host = base.Host
	}
}

func comicKMangaSlug(pathValue string) (string, bool) {
	segments := strings.Split(strings.Trim(pathValue, "/"), "/")
	if len(segments) != 2 || !strings.EqualFold(segments[0], "comic") {
		return "", false
	}
	slug := strings.TrimSpace(segments[1])
	if slug == "" {
		return "", false
	}
	return slug, true
}

func webtoonTitleFromURL(parsed *url.URL) string {
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) == 0 {
		return ""
	}
	last := segments[len(segments)-1]
	if strings.EqualFold(last, "list") && len(segments) >= 2 {
		last = segments[len(segments)-2]
	}
	decoded, err := url.PathUnescape(last)
	if err == nil {
		last = decoded
	}
	last = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(last, "-", " "), "_", " "))
	return strings.Join(strings.Fields(last), " ")
}

func trimAsuraSlugSuffix(title string) string {
	words := strings.Fields(title)
	if len(words) < 2 {
		return title
	}
	suffix := strings.ToLower(words[len(words)-1])
	if len(suffix) != 8 {
		return title
	}
	for _, char := range suffix {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return title
		}
	}
	return strings.Join(words[:len(words)-1], " ")
}

func titleFromMangaURL(parsed *url.URL) string {
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) == 0 {
		return ""
	}
	last := segments[len(segments)-1]
	if parsed.Hostname() == "mangadex.org" && len(segments) >= 3 && segments[0] == "title" {
		last = segments[len(segments)-1]
	}
	decoded, err := url.PathUnescape(last)
	if err == nil {
		last = decoded
	}
	last = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(last, "-", " "), "_", " "))
	if strings.EqualFold(last, "series") || strings.EqualFold(last, "title") {
		return ""
	}
	return strings.Join(strings.Fields(last), " ")
}
