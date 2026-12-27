package presentation

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

type Server struct {
	store            *model.Store
	library          *domain.Library
	scanner          *domain.Scanner
	logger           *slog.Logger
	httpLogOutput    io.Writer
	webDir           string
	databasePath     string
	downloadDir      string
	diskUsage        diskUsageCache
	previewMu        sync.Mutex
	previewPages     map[string]cachedPreviewPages
	coverCacheDir    string
	coverMu          sync.Mutex
	coverJobs        map[string]*coverCacheJob
	coverSem         chan struct{}
	coverSourceSem   map[string]chan struct{}
	coverBackfillMu  sync.Mutex
	coverBackfill    coverBackfillProgress
	ratingMu         sync.Mutex
	ratingActive     bool
	ratingHTTP       *http.Client
	ratingCatalogURL string
	ratingRankingURL string
}

type cachedPreviewPages struct {
	pages     []domain.Page
	expiresAt time.Time
}

func New(store *model.Store, library *domain.Library, scanner *domain.Scanner, webDir, databasePath, downloadDir string) *Server {
	server := &Server{store: store, library: library, scanner: scanner, webDir: filepath.Clean(webDir), databasePath: databasePath, downloadDir: downloadDir, previewPages: make(map[string]cachedPreviewPages), coverCacheDir: filepath.Join(filepath.Dir(databasePath), "covers"), coverJobs: make(map[string]*coverCacheJob), coverSem: make(chan struct{}, 4), ratingCatalogURL: model.MALMangaCatalogURL, ratingRankingURL: model.MALMangaRankingURL}
	if store != nil {
		if state, err := store.MangaRatingRefreshStatus(context.Background()); err == nil && state.State == "running" {
			state.State = "failed"
			state.Failed++
			state.LastError = appendRatingError(state.LastError, "rating refresh was interrupted by application restart")
			state.UpdatedAt = time.Now().UTC()
			_ = store.SetMangaRatingRefreshState(context.Background(), state)
		}
	}
	if scanner != nil {
		scanner.SetDownloadedChapterHook(server.updateDownloadedChapterUsage)
		scanner.SetAdFilteredChapterHook(server.invalidateMangaCoverAfterAdFilter)
	}
	return server
}

func (s *Server) App() *fiber.App {
	app := fiber.New(fiber.Config{DisableStartupMessage: true, AppName: "HakuNeko Go"})
	app.Use(requestLoggingMiddleware(s.httpLogOutput))
	app.Use(pollRequestSummaryMiddleware(s.httpLogOutput))
	app.Get("/api/status", s.getStatus)
	app.Get("/api/database/usage", s.getDatabaseUsage)
	app.Get("/api/queue", s.getQueue)
	app.Post("/api/queue/retry", s.retryQueueItem)
	app.Post("/api/queue/skip", s.skipQueueItems)
	app.Get("/api/settings", s.getSettings)
	app.Put("/api/settings", s.updateSettings)
	app.Get("/api/bookmarks", s.getBookmarks)
	app.Post("/api/bookmarks/link-source", s.linkBookmarkSource)
	app.Get("/api/manga-ratings/status", s.getMangaRatingRefreshStatus)
	app.Post("/api/manga-ratings/refresh", s.startMangaRatingRefresh)
	app.Get("/api/bookmarks/removal-preview", s.previewBookmarkRemoval)
	app.Post("/api/bookmarks/restore-deleted", s.restoreDeletedBookmark)
	app.Post("/api/bookmarks/detach", s.detachBookmark)
	app.Delete("/api/bookmarks/downloads", s.deleteBookmarkDownloads)
	app.Delete("/api/bookmarks/downloaded-chapter-files", s.deleteSelectedBookmarkDownloads)
	app.Delete("/api/bookmarks", s.removeBookmark)
	app.Get("/api/manga/covers/backfill", s.getCoverBackfillStatus)
	app.Post("/api/manga/covers/backfill", s.startCoverBackfill)
	app.Get("/api/manga/cover", s.getMangaCover)
	app.Get("/api/manga/chapters", s.getMangaChapters)
	app.Get("/api/manga/queue-status", s.getMangaQueueStatus)
	app.Put("/api/manga/chapter-read", s.setMangaChapterReadState)
	app.Post("/api/manga/queue-chapters", s.queueMangaChapters)
	app.Post("/api/manga/download", s.downloadMangaChapter)
	app.Get("/api/reader/pages", s.getReaderPages)
	app.Get("/api/reader/page", s.getReaderPage)
	app.Get("/api/reader/preview-page", s.getReaderPreviewPage)
	app.Get("/api/reader/progress", s.getReadingProgress)
	app.Post("/api/reader/progress", s.recordReadingProgress)
	app.Delete("/api/reader/progress", s.clearReadingProgress)
	app.Get("/api/sources", s.getSources)
	app.Get("/api/catalog", s.getCatalog)
	app.Post("/api/catalog/sync", s.syncCatalog)
	app.Post("/api/bookmarks/import-urls", s.importMangaURLs)
	app.Post("/api/import", s.importBookmarks)
	app.Post("/api/scan", s.startScan)
	app.Static("/", s.webDir, fiber.Static{Browse: false})
	return app
}

func (s *Server) getStatus(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
	defer cancel()
	summary, err := s.store.Summary(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	scan, err := s.store.ScanStatus(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	supported, unsupported, err := s.scanner.SupportedBookmarks(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	unsupportedSources, err := s.scanner.UnsupportedSources(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	connectorOutcomes, err := s.store.ConnectorOutcomes(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	queue, err := s.store.QueueCounts(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	disk, _, err := s.downloadUsage(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	downloads := s.scanner.CurrentDownloads()
	knownDownloads := make(map[string]struct{}, len(downloads))
	for _, download := range downloads {
		knownDownloads[download.Connector+"\x00"+download.MangaID+"\x00"+download.ChapterID] = struct{}{}
	}
	persistedDownloads, err := s.store.ListDownloadingChapters(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	for _, item := range persistedDownloads {
		key := item.Connector + "\x00" + item.MangaID + "\x00" + item.ChapterID
		if _, found := knownDownloads[key]; found {
			continue
		}
		downloads = append(downloads, domain.DownloadProgress{
			Active: true, Connector: item.Connector, MangaID: item.MangaID, MangaTitle: item.MangaTitle,
			ChapterID: item.ChapterID, ChapterTitle: item.Title, Language: item.Language,
			Phase: "progress unavailable", StartedAt: item.UpdatedAt,
		})
	}
	sort.Slice(downloads, func(i, j int) bool {
		if downloads[i].StartedAt.Equal(downloads[j].StartedAt) {
			return downloads[i].Connector < downloads[j].Connector
		}
		return downloads[i].StartedAt.Before(downloads[j].StartedAt)
	})
	download := domain.DownloadProgress{}
	if len(downloads) > 0 {
		download = downloads[0]
	}
	message := fmt.Sprintf("Automatic scans check English and Indonesian chapters from %d bookmarked manga. Missing chapters are saved in the local queue and downloaded in connector round-robin order. %d bookmarks use connectors still being ported.", supported, unsupported)
	return c.JSON(fiber.Map{
		"app":               "HakuNeko Go",
		"databaseMode":      "go-only",
		"database":          s.databasePath,
		"downloadDirectory": s.downloadDir,
		"bookmarkSource":    s.library.BookmarkSource(),
		"bookmarks":         summary,
		"scan":              scan,
		"queue":             queue,
		"download":          download,
		"downloads":         downloads,
		"diskUsage":         disk,
		"scannerAvailable":  supported > 0,
		"scannerMessage":    message,
		"scannerCoverage":   fiber.Map{"supported": supported, "unsupported": unsupported, "unsupportedSources": unsupportedSources},
		"connectorOutcomes": connectorOutcomes,
	})
}

func (s *Server) getQueue(c *fiber.Ctx) error {
	page := c.QueryInt("page", 1)
	if page < 1 {
		page = 1
	}
	limit := c.QueryInt("limit", 50)
	if limit < 1 || limit > 500 {
		limit = 50
	}
	items, total, err := s.store.SearchDownloadQueue(c.Context(), c.Query("q"), limit, (page-1)*limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	counts, err := s.store.QueueCounts(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	byConnector, err := s.store.QueueByConnector(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{
		"items": items, "total": total, "page": page, "limit": limit, "counts": counts,
		"byConnector": byConnector, "maxConcurrentDownloads": s.scanner.MaxConcurrentDownloads(),
	})
}

func (s *Server) getDatabaseUsage(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 10*time.Second)
	defer cancel()
	usage, err := s.store.DatabaseUsage(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(usage)
}

func (s *Server) retryQueueItem(c *fiber.Ctx) error {
	var request struct {
		Connector string `json:"connector"`
		MangaID   string `json:"mangaId"`
		ChapterID string `json:"chapterId"`
	}
	if err := c.BodyParser(&request); err != nil || request.Connector == "" || request.MangaID == "" || request.ChapterID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and chapterId are required")
	}
	retried, err := s.store.RetryFailedChapter(c.Context(), request.Connector, request.MangaID, request.ChapterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if !retried {
		return fiber.NewError(fiber.StatusConflict, "chapter is no longer in the failed queue")
	}
	return c.JSON(fiber.Map{"retried": true})
}

func (s *Server) getSettings(c *fiber.Ctx) error {
	hours, found, err := s.store.ConnectorRetryHours(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if !found {
		hours = int(s.scanner.ConnectorRetryDelay() / time.Hour)
	}
	rateLimitHours, found, err := s.store.RateLimitSkipHours(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if !found {
		rateLimitHours = int(s.scanner.RateLimitSkipDelay() / time.Hour)
	}
	maxConcurrentDownloads, found, err := s.store.MaxConcurrentDownloads(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if !found {
		maxConcurrentDownloads = s.scanner.MaxConcurrentDownloads()
	}
	return c.JSON(fiber.Map{"connectorRetryHours": hours, "rateLimitSkipHours": rateLimitHours, "maxConcurrentDownloads": maxConcurrentDownloads})
}

func (s *Server) updateSettings(c *fiber.Ctx) error {
	var request struct {
		ConnectorRetryHours    *int `json:"connectorRetryHours"`
		RateLimitSkipHours     *int `json:"rateLimitSkipHours"`
		MaxConcurrentDownloads *int `json:"maxConcurrentDownloads"`
	}
	if err := c.BodyParser(&request); err != nil || (request.ConnectorRetryHours == nil && request.RateLimitSkipHours == nil && request.MaxConcurrentDownloads == nil) {
		return fiber.NewError(fiber.StatusBadRequest, "connectorRetryHours, rateLimitSkipHours, or maxConcurrentDownloads is required")
	}
	if request.ConnectorRetryHours != nil && (*request.ConnectorRetryHours < 0 || *request.ConnectorRetryHours > 24*365) {
		return fiber.NewError(fiber.StatusBadRequest, "connectorRetryHours must be between 0 and 8760")
	}
	if request.RateLimitSkipHours != nil && (*request.RateLimitSkipHours < 0 || *request.RateLimitSkipHours > 24*365) {
		return fiber.NewError(fiber.StatusBadRequest, "rateLimitSkipHours must be between 0 and 8760")
	}
	if request.MaxConcurrentDownloads != nil && (*request.MaxConcurrentDownloads < model.MinMaxConcurrentDownloads || *request.MaxConcurrentDownloads > model.MaxMaxConcurrentDownloads) {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("maxConcurrentDownloads must be between %d and %d", model.MinMaxConcurrentDownloads, model.MaxMaxConcurrentDownloads))
	}
	if request.ConnectorRetryHours != nil {
		if err := s.store.SetConnectorRetryHours(c.Context(), *request.ConnectorRetryHours); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		s.scanner.SetConnectorRetryDelay(time.Duration(*request.ConnectorRetryHours) * time.Hour)
	}
	if request.RateLimitSkipHours != nil {
		if err := s.store.SetRateLimitSkipHours(c.Context(), *request.RateLimitSkipHours); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		s.scanner.SetRateLimitSkipDelay(time.Duration(*request.RateLimitSkipHours) * time.Hour)
	}
	if request.MaxConcurrentDownloads != nil {
		if err := s.store.SetMaxConcurrentDownloads(c.Context(), *request.MaxConcurrentDownloads); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if err := s.scanner.SetMaxConcurrentDownloads(*request.MaxConcurrentDownloads); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
	}
	return s.getSettings(c)
}

func (s *Server) startScan(c *fiber.Ctx) error {
	started, err := s.scanner.Start()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	status, err := s.store.ScanStatus(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"started": started, "scan": status})
}

func (s *Server) getBookmarks(c *fiber.Ctx) error {
	page := c.QueryInt("page", 1)
	if page < 1 {
		page = 1
	}
	limit := c.QueryInt("limit", 100)
	if limit < 1 || limit > 500 {
		limit = 100
	}
	query := c.Query("q")
	connector := c.Query("connector")
	allItems, total, err := s.store.ListBookmarks(c.Context(), "", "", 500, 0)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	for offset := len(allItems); offset < total; offset += 500 {
		batch, _, err := s.store.ListBookmarks(c.Context(), "", "", 500, offset)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		allItems = append(allItems, batch...)
	}
	matchingSources, matchingTotal, err := s.store.ListBookmarks(c.Context(), query, connector, 500, 0)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	matchingSourceKeys := make(map[string]struct{}, matchingTotal)
	for offset := len(matchingSources); offset < matchingTotal; offset += 500 {
		batch, _, err := s.store.ListBookmarks(c.Context(), query, connector, 500, offset)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		matchingSources = append(matchingSources, batch...)
	}
	for _, item := range matchingSources {
		matchingSourceKeys[canonicalBookmarkSourceKey(item.Connector, item.MangaID)] = struct{}{}
	}
	canonicalSources, err := s.store.ListCanonicalTitleSources(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	cachedChapters, err := s.store.ListCachedBookmarkChapters(c.Context(), "", "")
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	diskUsage, usage, err := s.downloadUsage(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	s.diskUsage.mu.Lock()
	downloadedKeys := s.diskUsage.byChapter
	s.diskUsage.mu.Unlock()
	cachedByTitle := make(map[string][]model.CachedChapter)
	for _, entry := range cachedChapters {
		key := downloadUsageKey(entry.Connector, entry.MangaID)
		cachedByTitle[key] = append(cachedByTitle[key], entry.Chapter)
	}
	for index := range allItems {
		item := &allItems[index]
		item.PageCountsReady = diskUsage.DownloadedReady
		if measured, found := usage[downloadUsageKey(item.Connector, item.MangaID)]; found {
			item.DownloadedBytes = measured.Bytes
			item.DownloadedChapters = measured.Chapters
			item.DownloadedPages = measured.Pages
			item.PendingPageCounts = measured.Chapters - measured.PageCountedChapters
			if item.PendingPageCounts < 0 {
				item.PendingPageCounts = 0
			}
			item.PageCountsReady = diskUsage.DownloadedReady && item.PendingPageCounts == 0
		}
		key := downloadUsageKey(item.Connector, item.MangaID)
		item.ReadingState = bookmarkReadingState(*item, cachedByTitle[key])
		if item.Connector == "nhentai" && item.LastReadChapter != "" {
			item.LastReadChapter = "Oneshot"
		}
	}
	allItems = groupCanonicalBookmarks(allItems, canonicalSources, cachedByTitle, downloadedKeys, diskUsage.DownloadedReady)
	filtered := make([]model.Bookmark, 0, len(allItems))
	downloadedFilter := c.Query("downloaded", "all")
	if downloadedFilter != "all" && downloadedFilter != "some" && downloadedFilter != "full" && downloadedFilter != "none" {
		downloadedFilter = "all"
	}
	readingFilter := c.Query("reading", "all")
	if readingFilter != "all" && readingFilter != "finished" && readingFilter != "started" && readingFilter != "not-finished" && readingFilter != "never-started" {
		readingFilter = "all"
	}
	for index := range allItems {
		item := &allItems[index]
		matched := false
		for _, source := range item.Sources {
			if _, ok := matchingSourceKeys[canonicalBookmarkSourceKey(source.Connector, source.MangaID)]; ok {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if downloadedFilter == "some" && item.DownloadedChapters == 0 {
			continue
		}
		if downloadedFilter == "none" && item.DownloadedChapters > 0 {
			continue
		}
		if downloadedFilter == "full" && !item.FullyDownloaded {
			continue
		}
		if readingFilter == "finished" && item.ReadingState != bookmarkReadingFinished {
			continue
		}
		if readingFilter == "started" && item.ReadingState != bookmarkReadingStarted {
			continue
		}
		if readingFilter == "never-started" && item.ReadingState != bookmarkReadingNotStarted {
			continue
		}
		if readingFilter == "not-finished" && item.ReadingState == bookmarkReadingFinished {
			continue
		}
		filtered = append(filtered, *item)
	}
	total = len(filtered)
	sortBookmarks(filtered, c.Query("sort", "title"), c.Query("direction", "asc"))
	pageCount := (total + limit - 1) / limit
	if pageCount > 0 && page > pageCount {
		page = pageCount
	}
	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	return c.JSON(fiber.Map{"items": filtered[start:end], "total": total, "page": page, "limit": limit, "downloadedReady": diskUsage.DownloadedReady})
}

func isFullyDownloaded(knownChapters, matchingDownloadedChapters int, downloadedReady bool) bool {
	return downloadedReady && knownChapters > 0 && matchingDownloadedChapters == knownChapters
}

func sortBookmarks(items []model.Bookmark, key, direction string) {
	switch key {
	case "source", "id", "downloaded", "size", "imported", "lastDownloaded", "lastRead", "rating":
	default:
		key = "title"
	}
	descending := direction == "desc"
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if key == "rating" {
			if left.Rating == nil && right.Rating != nil {
				return false
			}
			if left.Rating != nil && right.Rating == nil {
				return true
			}
			if left.Rating == nil && right.Rating == nil {
				return strings.Compare(strings.ToLower(left.Title), strings.ToLower(right.Title)) < 0
			}
		}
		comparison := 0
		switch key {
		case "source":
			leftSource, rightSource := left.ConnectorName, right.ConnectorName
			if leftSource == "" {
				leftSource = left.Connector
			}
			if rightSource == "" {
				rightSource = right.Connector
			}
			comparison = strings.Compare(strings.ToLower(leftSource), strings.ToLower(rightSource))
		case "id":
			comparison = strings.Compare(strings.ToLower(left.MangaID), strings.ToLower(right.MangaID))
		case "downloaded":
			comparison = compareDownloadedProgress(left, right)
			if comparison == 0 {
				comparison = compareInts(left.DownloadedPages, right.DownloadedPages)
			}
		case "size":
			comparison = compareInt64(left.DownloadedBytes, right.DownloadedBytes)
		case "rating":
			if *left.Rating < *right.Rating {
				comparison = -1
			} else if *left.Rating > *right.Rating {
				comparison = 1
			}
		case "imported":
			if left.ImportedAt.Before(right.ImportedAt) {
				comparison = -1
			} else if left.ImportedAt.After(right.ImportedAt) {
				comparison = 1
			}
		case "lastDownloaded":
			if left.LastDownloadedAt == nil && right.LastDownloadedAt != nil {
				comparison = -1
			} else if left.LastDownloadedAt != nil && right.LastDownloadedAt == nil {
				comparison = 1
			} else if left.LastDownloadedAt != nil && right.LastDownloadedAt != nil && left.LastDownloadedAt.Before(*right.LastDownloadedAt) {
				comparison = -1
			} else if left.LastDownloadedAt != nil && right.LastDownloadedAt != nil && left.LastDownloadedAt.After(*right.LastDownloadedAt) {
				comparison = 1
			}
		case "lastRead":
			if left.LastReadAt == nil && right.LastReadAt != nil {
				comparison = -1
			} else if left.LastReadAt != nil && right.LastReadAt == nil {
				comparison = 1
			} else if left.LastReadAt != nil && right.LastReadAt != nil && left.LastReadAt.Before(*right.LastReadAt) {
				comparison = -1
			} else if left.LastReadAt != nil && right.LastReadAt != nil && left.LastReadAt.After(*right.LastReadAt) {
				comparison = 1
			}
		default:
			comparison = strings.Compare(strings.ToLower(left.Title), strings.ToLower(right.Title))
		}
		if comparison == 0 {
			comparison = strings.Compare(strings.ToLower(left.Title), strings.ToLower(right.Title))
		}
		if descending {
			return comparison > 0
		}
		return comparison < 0
	})
}

func compareInts(left, right int) int {
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func compareDownloadedProgress(left, right model.Bookmark) int {
	// Use one as the denominator for an unknown chapter total so comparison stays transitive.
	leftTotal := left.KnownChapters
	if leftTotal < 1 {
		leftTotal = 1
	}
	rightTotal := right.KnownChapters
	if rightTotal < 1 {
		rightTotal = 1
	}
	leftProgress := int64(left.DownloadedChapters) * int64(rightTotal)
	rightProgress := int64(right.DownloadedChapters) * int64(leftTotal)
	return compareInt64(leftProgress, rightProgress)
}

func compareInt64(left, right int64) int {
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

type mangaChapterResponse struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Connector     string `json:"connector"`
	ConnectorName string `json:"connectorName"`
	MangaID       string `json:"mangaId"`
	Language      string `json:"language"`
	TitleKey      string `json:"titleKey"`
	Downloaded    bool   `json:"downloaded"`
	Read          bool   `json:"read"`
	PageCount     int    `json:"pageCount,omitempty"`
	Downloadable  bool   `json:"downloadable"`
	QueueState    string `json:"queueState,omitempty"`
	QueueError    string `json:"queueError,omitempty"`
}

func dedupeMangaChapterResponses(chapters []mangaChapterResponse) []mangaChapterResponse {
	result := make([]mangaChapterResponse, 0, len(chapters))
	indexByTitleKey := make(map[string]int, len(chapters))
	for _, chapter := range chapters {
		key := strings.TrimSpace(chapter.TitleKey)
		if key == "" {
			result = append(result, chapter)
			continue
		}
		index, found := indexByTitleKey[key]
		if !found {
			indexByTitleKey[key] = len(result)
			result = append(result, chapter)
			continue
		}

		current := result[index]
		preferred, other := current, chapter
		if mangaChapterResponsePriority(chapter) > mangaChapterResponsePriority(current) {
			preferred, other = chapter, current
		}
		preferred.Downloaded = current.Downloaded || chapter.Downloaded
		preferred.Read = current.Read || chapter.Read
		preferred.Downloadable = !preferred.Downloaded &&
			(current.Downloadable || chapter.Downloadable) &&
			preferred.QueueState != "queued" && preferred.QueueState != "downloading"
		if preferred.PageCount < other.PageCount {
			preferred.PageCount = other.PageCount
		}
		if preferred.ID == "" {
			preferred.ID = other.ID
		}
		if preferred.Title == "" {
			preferred.Title = other.Title
		}
		if preferred.Connector == "" {
			preferred.Connector = other.Connector
		}
		if preferred.ConnectorName == "" {
			preferred.ConnectorName = other.ConnectorName
		}
		if preferred.MangaID == "" {
			preferred.MangaID = other.MangaID
		}
		if preferred.Language == "" {
			preferred.Language = other.Language
		}
		if preferred.QueueError == "" {
			preferred.QueueError = other.QueueError
		}
		result[index] = preferred
	}
	return result
}

// MangaDot has returned the same numbered chapter with both "Chapter N" and
// "Episode N" labels across scans. Treat those labels as aliases only when
// the exact source and language match. Keep the downloaded title key on the
// response because reader routes resolve local archives by that key.
func downloadedMangaChapterForTitle(connector, title, chapterNumber, language string, localByKey map[string]model.DownloadedChapter) (model.DownloadedChapter, bool) {
	key := domain.ChapterTitleKey(title, language)
	if downloaded, found := localByKey[key]; found {
		return downloaded, true
	}
	if !strings.EqualFold(strings.TrimSpace(connector), "mangadot") {
		return model.DownloadedChapter{}, false
	}
	if chapterNumber = strings.TrimSpace(chapterNumber); chapterNumber != "" {
		for _, alias := range []string{"Chapter " + chapterNumber, "Episode " + chapterNumber} {
			if downloaded, found := localByKey[domain.ChapterTitleKey(alias, language)]; found {
				return downloaded, true
			}
		}
	}
	alias, ok := mangaDotChapterEpisodeAlias(title)
	if !ok {
		return model.DownloadedChapter{}, false
	}
	downloaded, found := localByKey[domain.ChapterTitleKey(alias, language)]
	return downloaded, found
}

func mangaDotBareChapterTitle(title string) bool {
	parts := strings.Fields(domain.NormalizeChapterTitle(title))
	if len(parts) != 1 {
		return false
	}
	_, err := strconv.ParseFloat(parts[0], 64)
	return err == nil
}

func mangaDotChapterEpisodeAlias(title string) (string, bool) {
	parts := strings.Fields(domain.NormalizeChapterTitle(title))
	if len(parts) != 2 {
		return "", false
	}
	if parts[1] == "" || parts[1][0] < '0' || parts[1][0] > '9' {
		return "", false
	}
	if _, err := strconv.ParseFloat(parts[1], 64); err != nil {
		return "", false
	}
	switch parts[0] {
	case "chapter":
		return "Episode " + parts[1], true
	case "episode":
		return "Chapter " + parts[1], true
	default:
		return "", false
	}
}

func mangaChapterResponsePriority(chapter mangaChapterResponse) int {
	priority := 0
	switch chapter.QueueState {
	case "downloading":
		priority = 50
	case "queued":
		priority = 40
	case "error":
		priority = 30
	case "skipped":
		priority = 20
	}
	if chapter.ID != "" {
		priority += 2
	}
	if chapter.Downloadable {
		priority++
	}
	return priority
}

func (s *Server) getMangaChapters(c *fiber.Ctx) error {
	connector, mangaID := c.Query("connector"), c.Query("mangaId")
	if connector == "" || mangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 45*time.Second)
	defer cancel()
	bookmark, err := s.store.GetBookmark(ctx, connector, mangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	lastReadValue, hasLastRead, err := s.store.GetReadingProgress(ctx, connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	var lastRead *model.ReadingProgress
	if hasLastRead {
		lastRead = &lastReadValue
	}
	downloaded, err := s.store.ListDownloadedChapters(ctx, connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	cached, err := s.store.ListCachedChapters(ctx, connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	queueStates, err := s.store.ListChapterQueueStates(ctx, connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	readChapterKeys, err := s.store.ListChapterReadTitleKeys(ctx, connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	cacheOnly := c.Query("cached") == "1"
	sourceError := ""
	var remote []domain.Chapter
	var sourceErr error
	if !cacheOnly {
		remote, sourceErr = s.scanner.ListMangaChapters(ctx, bookmark)
		if sourceErr != nil {
			sourceError = sourceErr.Error()
		}
	}
	canonicalTitleKey, canonicalChapterID := "", ""
	if connector == "nhentai" {
		candidates := remote
		if sourceErr != nil || len(candidates) == 0 {
			candidates = make([]domain.Chapter, 0, len(cached))
			for _, chapter := range cached {
				candidates = append(candidates, domain.Chapter{ID: chapter.ID, Title: chapter.Title, Language: chapter.Language})
			}
		}
		for _, chapter := range candidates {
			if strings.EqualFold(strings.TrimSpace(chapter.Title), "Oneshot") {
				canonicalTitleKey = domain.ChapterTitleKey("Oneshot", chapter.Language)
				canonicalChapterID = chapter.ID
				break
			}
		}
	}
	localByKey := make(map[string]model.DownloadedChapter, len(downloaded))
	for _, chapter := range downloaded {
		if connector == "nhentai" && canonicalTitleKey != "" {
			chapter.Title = "Oneshot"
			chapter.TitleKey = canonicalTitleKey
		}
		localByKey[chapter.TitleKey] = chapter
	}
	chapters := make([]mangaChapterResponse, 0, len(cached)+len(downloaded))
	seen := make(map[string]bool, len(downloaded))
	if hasLastRead && connector == "nhentai" && canonicalTitleKey != "" {
		lastReadValue.ChapterTitle = "Oneshot"
		lastReadValue.TitleKey = canonicalTitleKey
		if canonicalChapterID != "" {
			lastReadValue.ChapterID = canonicalChapterID
		}
		lastRead = &lastReadValue
	}
	if cacheOnly || sourceErr != nil {
		for _, chapter := range cached {
			title := chapter.Title
			if connector == "asurascans" {
				title = domain.CleanAsuraChapterTitle(title)
			}
			titleKey := domain.ChapterTitleKey(title, chapter.Language)
			if titleKey == "" {
				continue
			}
			downloadedChapter, isDownloaded := downloadedMangaChapterForTitle(connector, title, chapter.Number, chapter.Language, localByKey)
			if isDownloaded {
				if strings.EqualFold(connector, "mangadot") && chapter.Number != "" && mangaDotBareChapterTitle(title) {
					title = downloadedChapter.Title
				}
				titleKey = downloadedChapter.TitleKey
				seen[titleKey] = true
			}
			chapters = append(chapters, mangaChapterResponse{
				ID: chapter.ID, Title: title, Connector: connector, ConnectorName: bookmark.ConnectorName, MangaID: mangaID, Language: chapter.Language, TitleKey: titleKey,
				Downloaded: isDownloaded, Read: readChapterKeys[titleKey] || readChapterKeys[domain.ChapterTitleKey(title, chapter.Language)], PageCount: downloadedChapter.PageCount, Downloadable: false,
				QueueState: queueStates[chapter.ID].State, QueueError: queueStates[chapter.ID].Error,
			})
		}
	} else {
		for _, chapter := range remote {
			if strings.TrimSpace(chapter.Title) == "" {
				continue
			}
			language := chapter.Language
			title := chapter.Title
			if connector == "asurascans" {
				title = domain.CleanAsuraChapterTitle(title)
			}
			titleKey := domain.ChapterTitleKey(title, language)
			if titleKey == "" {
				continue
			}
			downloadedChapter, isDownloaded := downloadedMangaChapterForTitle(connector, title, chapter.Number, language, localByKey)
			if isDownloaded {
				if strings.EqualFold(connector, "mangadot") && chapter.Number != "" && mangaDotBareChapterTitle(title) {
					title = downloadedChapter.Title
				}
				titleKey = downloadedChapter.TitleKey
				seen[titleKey] = true
			}
			chapters = append(chapters, mangaChapterResponse{
				ID: chapter.ID, Title: title, Connector: connector, ConnectorName: bookmark.ConnectorName, MangaID: mangaID, Language: language, TitleKey: titleKey,
				Downloaded:   isDownloaded,
				Read:         readChapterKeys[titleKey] || readChapterKeys[domain.ChapterTitleKey(title, language)],
				PageCount:    downloadedChapter.PageCount,
				Downloadable: chapter.ID != "" && (language == "en" || language == "id") && !isDownloaded && queueStates[chapter.ID].State != "queued" && queueStates[chapter.ID].State != "downloading",
				QueueState:   queueStates[chapter.ID].State, QueueError: queueStates[chapter.ID].Error,
			})
		}
	}
	for _, chapter := range downloaded {
		if connector == "nhentai" && canonicalTitleKey != "" {
			chapter.Title = "Oneshot"
			chapter.TitleKey = canonicalTitleKey
		}
		if !seen[chapter.TitleKey] {
			chapters = append(chapters, mangaChapterResponse{Title: chapter.Title, Connector: connector, ConnectorName: bookmark.ConnectorName, MangaID: mangaID, TitleKey: chapter.TitleKey, Downloaded: true, Read: readChapterKeys[chapter.TitleKey], PageCount: chapter.PageCount})
		}
	}
	chapters = dedupeMangaChapterResponses(chapters)
	downloadedCount := 0
	downloadedPageCount := 0
	pageCountsReady := true
	for _, chapter := range chapters {
		if chapter.Downloaded {
			downloadedCount++
			if chapter.PageCount < 1 {
				pageCountsReady = false
			} else {
				downloadedPageCount += chapter.PageCount
			}
		}
	}
	if refreshed, refreshErr := s.store.GetBookmark(ctx, connector, mangaID); refreshErr == nil {
		bookmark = refreshed
	}
	return c.JSON(fiber.Map{
		"bookmark": bookmark, "chapters": chapters, "sourceError": sourceError, "lastRead": lastRead,
		"cacheUsed": (cacheOnly || sourceErr != nil) && len(cached) > 0, "refreshing": cacheOnly, "total": len(chapters),
		"downloadedCount": downloadedCount, "availableCount": len(chapters) - downloadedCount,
		"downloadedPageCount": downloadedPageCount, "pageCountsReady": pageCountsReady,
	})
}

func (s *Server) getMangaQueueStatus(c *fiber.Ctx) error {
	connector, mangaID := c.Query("connector"), c.Query("mangaId")
	if connector == "" || mangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	states, err := s.store.ListChapterQueueStates(c.Context(), connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"items": states})
}

func (s *Server) setMangaChapterReadState(c *fiber.Ctx) error {
	var request struct {
		Connector string `json:"connector"`
		MangaID   string `json:"mangaId"`
		ChapterID string `json:"chapterId"`
		TitleKey  string `json:"titleKey"`
		Title     string `json:"title"`
		Read      *bool  `json:"read"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid chapter read-state request")
	}
	request.Connector = strings.ToLower(strings.TrimSpace(request.Connector))
	request.MangaID = strings.TrimSpace(request.MangaID)
	request.ChapterID = strings.TrimSpace(request.ChapterID)
	request.TitleKey = strings.TrimSpace(request.TitleKey)
	request.Title = strings.TrimSpace(request.Title)
	if request.Connector == "" || request.MangaID == "" || request.TitleKey == "" || request.Title == "" || request.Read == nil {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, titleKey, title, and read are required")
	}
	if _, err := s.store.GetBookmark(c.Context(), request.Connector, request.MangaID); errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	} else if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if err := s.store.SetChapterReadState(c.Context(), request.Connector, request.MangaID, request.ChapterID, request.TitleKey, request.Title, *request.Read); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"read": *request.Read})
}

func (s *Server) queueMangaChapters(c *fiber.Ctx) error {
	var request struct {
		Connector  string   `json:"connector"`
		MangaID    string   `json:"mangaId"`
		ChapterIDs []string `json:"chapterIds"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid chapter queue request")
	}
	if request.Connector == "" || request.MangaID == "" || len(request.ChapterIDs) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and chapterIds are required")
	}
	if len(request.ChapterIDs) > 1000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "a single request can queue at most 1000 chapters")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 45*time.Second)
	defer cancel()
	if deleted, found, err := s.store.GetDeletedTitle(ctx, request.Connector, request.MangaID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	} else if found {
		return fiber.NewError(fiber.StatusConflict, deleted.WarningAt(time.Now().UTC()))
	}
	bookmark, err := s.store.GetBookmark(ctx, request.Connector, request.MangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	queued, err := s.scanner.QueueMangaChapters(ctx, bookmark, request.ChapterIDs)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	return c.JSON(fiber.Map{"queued": queued, "requested": len(request.ChapterIDs)})
}

func (s *Server) downloadMangaChapter(c *fiber.Ctx) error {
	var request struct {
		Connector string `json:"connector"`
		MangaID   string `json:"mangaId"`
		ChapterID string `json:"chapterId"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid chapter download request")
	}
	if request.Connector == "" || request.MangaID == "" || request.ChapterID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and chapterId are required")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 3*time.Minute)
	defer cancel()
	if deleted, found, err := s.store.GetDeletedTitle(ctx, request.Connector, request.MangaID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	} else if found {
		return fiber.NewError(fiber.StatusConflict, deleted.WarningAt(time.Now().UTC()))
	}
	bookmark, err := s.store.GetBookmark(ctx, request.Connector, request.MangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	chapter, err := s.scanner.DownloadMangaChapter(ctx, bookmark, request.ChapterID)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	return c.JSON(fiber.Map{"chapter": chapter})
}

func previewPagesKey(connector, mangaID, chapterID string) string {
	return strings.Join([]string{connector, mangaID, chapterID}, "\x00")
}

func (s *Server) cacheReaderPreviewPages(connector, mangaID, chapterID string, pages []domain.Page) {
	now := time.Now()
	key := previewPagesKey(connector, mangaID, chapterID)
	copyOfPages := append([]domain.Page(nil), pages...)
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	if s.previewPages == nil {
		s.previewPages = make(map[string]cachedPreviewPages)
	}
	for oldKey, cached := range s.previewPages {
		if !now.Before(cached.expiresAt) {
			delete(s.previewPages, oldKey)
		}
	}
	if len(s.previewPages) >= 64 {
		oldestKey := ""
		var oldestExpiry time.Time
		for oldKey, cached := range s.previewPages {
			if oldestKey == "" || cached.expiresAt.Before(oldestExpiry) {
				oldestKey, oldestExpiry = oldKey, cached.expiresAt
			}
		}
		delete(s.previewPages, oldestKey)
	}
	s.previewPages[key] = cachedPreviewPages{pages: copyOfPages, expiresAt: now.Add(30 * time.Minute)}
}

func (s *Server) cachedReaderPreviewPage(connector, mangaID, chapterID string, index int) (domain.Page, bool) {
	key := previewPagesKey(connector, mangaID, chapterID)
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	cached, found := s.previewPages[key]
	if !found {
		return domain.Page{}, false
	}
	if !time.Now().Before(cached.expiresAt) {
		delete(s.previewPages, key)
		return domain.Page{}, false
	}
	if index < 0 || index >= len(cached.pages) {
		return domain.Page{}, false
	}
	return cached.pages[index], true
}

func (s *Server) getReaderPreviewPage(c *fiber.Ctx) error {
	connector, mangaID, chapterID := c.Query("connector"), c.Query("mangaId"), c.Query("chapterId")
	if connector == "" || mangaID == "" || chapterID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and chapterId are required for a live preview page")
	}
	pageIndex, err := strconv.Atoi(c.Query("index", "-1"))
	if err != nil || pageIndex < 0 {
		return fiber.NewError(fiber.StatusBadRequest, "preview page index is invalid")
	}
	if _, err := s.store.GetBookmark(c.Context(), connector, mangaID); errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	} else if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	page, found := s.cachedReaderPreviewPage(connector, mangaID, chapterID, pageIndex)
	if !found {
		return fiber.NewError(fiber.StatusGone, "live preview expired or page index is unavailable; reopen the chapter to refresh its source links")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 90*time.Second)
	defer cancel()
	data, contentType, err := s.scanner.FetchPreviewPage(ctx, connector, page)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, fmt.Sprintf("load preview page %d: %v", pageIndex+1, err))
	}
	c.Set(fiber.HeaderContentType, contentType)
	c.Set(fiber.HeaderCacheControl, "private, max-age=300")
	return c.Send(data)
}

type readerProgressRequest struct {
	Connector string `json:"connector"`
	MangaID   string `json:"mangaId"`
	ChapterID string `json:"chapterId"`
	TitleKey  string `json:"titleKey"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Page      int    `json:"page"`
	PageCount int    `json:"pageCount"`
}

func (s *Server) getReadingProgress(c *fiber.Ctx) error {
	connector := strings.TrimSpace(c.Query("connector"))
	mangaID := strings.TrimSpace(c.Query("mangaId"))
	if connector == "" || mangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	if _, err := s.store.GetBookmark(c.Context(), connector, mangaID); errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	} else if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	progress, found, err := s.store.GetReadingProgress(c.Context(), connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if !found {
		return c.JSON(fiber.Map{"progress": nil})
	}
	return c.JSON(fiber.Map{"progress": progress})
}

func (s *Server) recordReadingProgress(c *fiber.Ctx) error {
	var request readerProgressRequest
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid reading progress request")
	}
	request.Connector = strings.TrimSpace(request.Connector)
	request.MangaID = strings.TrimSpace(request.MangaID)
	request.ChapterID = strings.TrimSpace(request.ChapterID)
	request.TitleKey = strings.TrimSpace(request.TitleKey)
	request.Title = strings.TrimSpace(request.Title)
	request.Status = strings.TrimSpace(request.Status)
	if request.Connector == "" || request.MangaID == "" || (request.ChapterID == "" && request.TitleKey == "") || request.Title == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, chapterId or titleKey, and title are required")
	}
	if request.Status == "" {
		request.Status = model.ReadingStatusStarted
	}
	if request.Status != model.ReadingStatusStarted && request.Status != model.ReadingStatusRead {
		return fiber.NewError(fiber.StatusBadRequest, "status must be started or read")
	}
	if request.Page < 1 {
		request.Page = 1
	}
	if request.PageCount > 0 && request.Page > request.PageCount {
		return fiber.NewError(fiber.StatusBadRequest, "page cannot exceed pageCount")
	}
	if request.Status == model.ReadingStatusRead && (request.PageCount < 1 || request.Page < request.PageCount) {
		return fiber.NewError(fiber.StatusBadRequest, "a chapter can be marked read only after reaching its final page")
	}
	if _, err := s.store.GetBookmark(c.Context(), request.Connector, request.MangaID); errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	} else if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	var saveErr error
	if request.Status == model.ReadingStatusRead {
		saveErr = s.store.CompleteReadingProgressAtPage(c.Context(), request.Connector, request.MangaID, request.ChapterID, request.TitleKey, request.Title, request.Page)
	} else {
		saveErr = s.store.RecordReadingProgressAtPage(c.Context(), request.Connector, request.MangaID, request.ChapterID, request.TitleKey, request.Title, request.Page)
	}
	if saveErr != nil {
		return fiber.NewError(fiber.StatusInternalServerError, saveErr.Error())
	}
	progress, found, err := s.store.GetReadingProgress(c.Context(), request.Connector, request.MangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if !found {
		return fiber.NewError(fiber.StatusInternalServerError, "saved reading progress could not be read back")
	}
	return c.JSON(fiber.Map{"progress": progress})
}

func (s *Server) clearReadingProgress(c *fiber.Ctx) error {
	var request readerProgressRequest
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid reading progress request")
	}
	request.Connector = strings.TrimSpace(request.Connector)
	request.MangaID = strings.TrimSpace(request.MangaID)
	if request.Connector == "" || request.MangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	if _, err := s.store.GetBookmark(c.Context(), request.Connector, request.MangaID); errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	} else if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	cleared, err := s.store.ClearReadingProgress(c.Context(), request.Connector, request.MangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"cleared": cleared})
}

func (s *Server) getReaderPages(c *fiber.Ctx) error {
	if chapterID := c.Query("chapterId"); chapterID != "" {
		connector, mangaID := c.Query("connector"), c.Query("mangaId")
		if connector == "" || mangaID == "" {
			return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required for a live preview")
		}
		ctx, cancel := context.WithTimeout(c.Context(), 45*time.Second)
		defer cancel()
		bookmark, err := s.store.GetBookmark(ctx, connector, mangaID)
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
		}
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		chapter, sourcePages, err := s.scanner.PreviewMangaChapter(ctx, bookmark, chapterID)
		if err != nil {
			return fiber.NewError(fiber.StatusBadGateway, err.Error())
		}
		s.cacheReaderPreviewPages(connector, mangaID, chapterID, sourcePages)
		pages := make([]fiber.Map, 0, len(sourcePages))
		for index := range sourcePages {
			query := url.Values{}
			query.Set("connector", connector)
			query.Set("mangaId", mangaID)
			query.Set("chapterId", chapterID)
			query.Set("index", strconv.Itoa(index))
			pages = append(pages, fiber.Map{"index": index, "pageIndex": index, "url": "/api/reader/preview-page?" + query.Encode()})
		}
		return c.JSON(fiber.Map{"mangaTitle": bookmark.Title, "tags": bookmark.Tags, "title": chapter.Title, "titleKey": domain.ChapterTitleKey(chapter.Title, chapter.Language), "pages": pages, "live": true})
	}
	chapter, archive, err := s.readerArchive(c)
	if err != nil {
		return err
	}
	defer archive.Close()
	mangaTitle := filepath.Base(filepath.Dir(chapter.Path))
	mangaTags := []string{}
	bookmark, bookmarkErr := s.store.GetBookmark(c.Context(), chapter.Connector, chapter.MangaID)
	if bookmarkErr == nil {
		mangaTags = bookmark.Tags
		if strings.TrimSpace(bookmark.Title) != "" {
			mangaTitle = bookmark.Title
		}
	} else if bookmarkErr != nil && !errors.Is(bookmarkErr, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusInternalServerError, bookmarkErr.Error())
	}
	pages := make([]fiber.Map, 0)
	for index, file := range archive.File {
		if !domain.IsImageArchiveEntry(file) {
			continue
		}
		pages = append(pages, fiber.Map{"index": index, "pageIndex": len(pages), "name": filepath.Base(file.Name)})
	}
	if len(pages) == 0 {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "downloaded chapter archive contains no readable images")
	}
	return c.JSON(fiber.Map{"mangaTitle": mangaTitle, "tags": mangaTags, "title": chapter.Title, "titleKey": chapter.TitleKey, "pages": pages})
}

func (s *Server) getReaderPage(c *fiber.Ctx) error {
	chapter, archive, err := s.readerArchive(c)
	if err != nil {
		return err
	}
	defer archive.Close()
	pageIndex, err := strconv.Atoi(c.Query("index", "-1"))
	if err != nil || pageIndex < 0 || pageIndex >= len(archive.File) || !domain.IsImageArchiveEntry(archive.File[pageIndex]) {
		return fiber.NewError(fiber.StatusNotFound, "chapter page not found")
	}
	file := archive.File[pageIndex]
	page, err := file.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not open chapter page")
	}
	defer page.Close()
	data, err := io.ReadAll(io.LimitReader(page, 80<<20+1))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not read chapter page")
	}
	if len(data) > 80<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "chapter page exceeds the 80 MiB reader limit")
	}
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(file.Name)))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	c.Set(fiber.HeaderContentType, contentType)
	c.Set(fiber.HeaderCacheControl, "private, max-age=300")
	_ = chapter
	return c.Send(data)
}

func (s *Server) readerArchive(c *fiber.Ctx) (model.DownloadedChapter, *zip.ReadCloser, error) {
	connector, mangaID, titleKey := c.Query("connector"), c.Query("mangaId"), c.Query("titleKey")
	if connector == "" || mangaID == "" || titleKey == "" {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and titleKey are required")
	}
	chapter, err := s.store.GetDownloadedChapter(c.Context(), connector, mangaID, titleKey)
	if errors.Is(err, os.ErrNotExist) {
		// GetDownloadedChapter removes a stale DB row when its archive is gone.
		// Drop the corresponding disk-usage cache too, so the library stops
		// counting the missing chapter without waiting for the daily refresh.
		s.invalidateDownloadUsage()
	}
	if (errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist)) && strings.EqualFold(connector, "nhentai") && strings.EqualFold(strings.TrimSpace(titleKey), "oneshot") {
		chapter, err = s.resolveNHentaiOneshotArchive(c, mangaID)
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusNotFound, "downloaded chapter not found")
	}
	var fiberErr *fiber.Error
	if errors.As(err, &fiberErr) {
		return model.DownloadedChapter{}, nil, fiberErr
	}
	if err != nil {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	path, err := s.safeDownloadedPath(chapter.Path)
	if err != nil {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusForbidden, "chapter archive is outside the configured download directory")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusUnsupportedMediaType, "downloaded chapter is not a readable CBZ archive")
	}
	return chapter, archive, nil
}

func (s *Server) resolveNHentaiOneshotArchive(c *fiber.Ctx, mangaID string) (model.DownloadedChapter, error) {
	cached, err := s.store.ListCachedChapters(c.Context(), "nhentai", mangaID)
	if err != nil {
		return model.DownloadedChapter{}, err
	}
	preferredKeys := make(map[string]bool, 1)
	for _, chapter := range cached {
		if strings.EqualFold(strings.TrimSpace(chapter.Title), "oneshot") {
			preferredKeys[domain.ChapterTitleKey("Oneshot", chapter.Language)] = true
		}
	}
	chapters, err := s.store.ListDownloadedChapters(c.Context(), "nhentai", mangaID)
	if err != nil {
		return model.DownloadedChapter{}, err
	}
	var match model.DownloadedChapter
	for _, chapter := range chapters {
		if !strings.HasPrefix(strings.ToLower(chapter.TitleKey), "oneshot lang ") {
			continue
		}
		if preferredKeys[chapter.TitleKey] {
			chapter.Title = "Oneshot"
			return chapter, nil
		}
		if match.TitleKey != "" {
			return model.DownloadedChapter{}, fiber.NewError(fiber.StatusConflict, "multiple downloaded nHentai language variants match this Oneshot link")
		}
		match = chapter
	}
	if match.TitleKey == "" {
		return model.DownloadedChapter{}, sql.ErrNoRows
	}
	match.Title = "Oneshot"
	return match, nil
}

func (s *Server) safeDownloadedPath(path string) (string, error) {
	root, err := filepath.EvalSymlinks(s.downloadDir)
	if err != nil {
		root, err = filepath.Abs(s.downloadDir)
	}
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", errors.New("chapter path escapes the download directory")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("chapter archive is not a regular file")
	}
	return resolved, nil
}

func (s *Server) importBookmarks(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 10*time.Second)
	defer cancel()
	report, err := s.library.ImportLegacy(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(report)
}
