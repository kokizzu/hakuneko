package domain

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kokizzu/hakuneko-modern/model"
)

type Scanner struct {
	store                 *model.Store
	connectors            map[string]Connector
	clients               map[string]*http.Client
	clientMu              sync.Mutex
	downloadDir           string
	useSubdirectory       bool
	chapterFormat         string
	connectorRetryDelay   time.Duration
	rateLimitSkipDelay    time.Duration
	adSignaturesOnce      sync.Once
	adSignatures          []model.AdImageSignature
	adSignaturesErr       error
	adManifestMu          sync.Mutex
	adFilteredChapterHook func(model.ExistingChapter, int)
	mu                    sync.Mutex
	titleLocks            keyedLockSet
	fileLocks             keyedLockSet
	progressMu            sync.RWMutex
	queueCursorMu         sync.Mutex
	running               bool
	queueWorkerRunning    bool
	lastQueueConnector    string
	activeQueueSources    map[string]struct{}
	currentDownloads      map[string]DownloadProgress
	queueWake             chan struct{}
	maxConcurrent         int
	downloadedChapterHook func(model.ExistingChapter)
}

type DownloadProgress struct {
	Active       bool      `json:"active"`
	Connector    string    `json:"connector"`
	MangaID      string    `json:"mangaId"`
	MangaTitle   string    `json:"mangaTitle"`
	ChapterID    string    `json:"chapterId"`
	ChapterTitle string    `json:"chapterTitle"`
	Language     string    `json:"language"`
	Phase        string    `json:"phase"`
	PagesDone    int       `json:"pagesDone"`
	PagesTotal   int       `json:"pagesTotal"`
	StartedAt    time.Time `json:"startedAt"`
}

func (s *Scanner) CurrentDownload() DownloadProgress {
	downloads := s.CurrentDownloads()
	if len(downloads) == 0 {
		return DownloadProgress{}
	}
	return downloads[0]
}

func (s *Scanner) setDownloadProgress(progress DownloadProgress) {
	s.progressMu.Lock()
	if s.currentDownloads == nil {
		s.currentDownloads = make(map[string]DownloadProgress)
	}
	s.currentDownloads[downloadProgressKey(progress)] = progress
	s.progressMu.Unlock()
}

func (s *Scanner) clearDownloadProgress(progress DownloadProgress) {
	s.progressMu.Lock()
	delete(s.currentDownloads, downloadProgressKey(progress))
	s.progressMu.Unlock()
}

func (s *Scanner) CurrentDownloads() []DownloadProgress {
	s.progressMu.RLock()
	defer s.progressMu.RUnlock()
	downloads := make([]DownloadProgress, 0, len(s.currentDownloads))
	for _, progress := range s.currentDownloads {
		downloads = append(downloads, progress)
	}
	sort.Slice(downloads, func(i, j int) bool {
		if downloads[i].StartedAt.Equal(downloads[j].StartedAt) {
			if downloads[i].Connector == downloads[j].Connector {
				return downloads[i].ChapterID < downloads[j].ChapterID
			}
			return downloads[i].Connector < downloads[j].Connector
		}
		return downloads[i].StartedAt.Before(downloads[j].StartedAt)
	})
	return downloads
}

func downloadProgressKey(progress DownloadProgress) string {
	return progress.Connector + "\x00" + progress.MangaID + "\x00" + progress.ChapterID
}

func (s *Scanner) StartQueueWorker() {
	s.startDownloadQueueWorker(context.Background())
}

func (s *Scanner) MaxConcurrentDownloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxConcurrent
}

func (s *Scanner) SetMaxConcurrentDownloads(limit int) error {
	if limit < model.MinMaxConcurrentDownloads || limit > model.MaxMaxConcurrentDownloads {
		return fmt.Errorf("maximum concurrent downloads must be between %d and %d", model.MinMaxConcurrentDownloads, model.MaxMaxConcurrentDownloads)
	}
	s.mu.Lock()
	s.maxConcurrent = limit
	s.mu.Unlock()
	s.wakeQueueWorker()
	return nil
}

func (s *Scanner) wakeQueueWorker() {
	select {
	case s.queueWake <- struct{}{}:
	default:
	}
}

type connectorScanSummary struct {
	attempted int
	failed    int
	lastError string
}

var connectorHTTPStatus = regexp.MustCompile(`(?i)\b(?:HTTP(?:/\d+(?:\.\d+)?)?\s+|status(?:\s+code)?\s*[:=]?\s*)([1-5][0-9]{2})\b`)

func NewScanner(store *model.Store, downloadDir string, useSubdirectory bool, chapterFormat string) *Scanner {
	if chapterFormat == "" {
		chapterFormat = ".cbz"
	}
	if !strings.HasPrefix(chapterFormat, ".") {
		chapterFormat = "." + chapterFormat
	}
	return &Scanner{
		store:               store,
		connectors:          NewConnectors(),
		clients:             make(map[string]*http.Client),
		downloadDir:         downloadDir,
		useSubdirectory:     useSubdirectory,
		chapterFormat:       chapterFormat,
		connectorRetryDelay: 14 * 24 * time.Hour,
		rateLimitSkipDelay:  24 * time.Hour,
		activeQueueSources:  make(map[string]struct{}),
		currentDownloads:    make(map[string]DownloadProgress),
		queueWake:           make(chan struct{}, 1),
		maxConcurrent:       model.DefaultMaxConcurrentDownloads,
	}
}

func (s *Scanner) SetDownloadedChapterHook(hook func(model.ExistingChapter)) {
	s.downloadedChapterHook = hook
}

func (s *Scanner) SetAdFilteredChapterHook(hook func(model.ExistingChapter, int)) {
	s.adFilteredChapterHook = hook
}

func (s *Scanner) notifyDownloadedChapter(item model.ExistingChapter) {
	if s.downloadedChapterHook != nil {
		s.downloadedChapterHook(item)
	}
}

func (s *Scanner) notifyAdFilteredChapter(item model.ExistingChapter, removedPages int) {
	if removedPages > 0 && s.adFilteredChapterHook != nil {
		s.adFilteredChapterHook(item, removedPages)
	}
}

func (s *Scanner) confirmedAdImageSignatures(ctx context.Context) ([]model.AdImageSignature, error) {
	if s.store == nil {
		return nil, nil
	}
	s.adSignaturesOnce.Do(func() {
		s.adSignatures, s.adSignaturesErr = s.store.ListAdImageSignatures(ctx, "confirmed-ad")
	})
	return s.adSignatures, s.adSignaturesErr
}

// clientFor returns a reusable HTTP client with a cookie jar isolated to one
// connector. Connector cookies persist across that connector's requests but
// are never shared with a different source.
func (s *Scanner) clientFor(connector string) *http.Client {
	connector = strings.TrimSpace(connector)
	if connector == "" {
		connector = "unknown"
	}
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if client := s.clients[connector]; client != nil {
		return client
	}
	jar, _ := cookiejar.New(nil)
	var client *http.Client
	if connector == "mangadex" {
		client = newMangaDexRateLimitedClient(90*time.Second, jar)
	} else {
		client = newUpstreamRateLimitedClient(90*time.Second, jar)
	}
	s.clients[connector] = client
	return client
}

func (s *Scanner) SetConnectorRetryDelay(delay time.Duration) {
	if delay < 0 {
		delay = 14 * 24 * time.Hour
	}
	s.mu.Lock()
	s.connectorRetryDelay = delay
	s.mu.Unlock()
}

func (s *Scanner) ConnectorRetryDelay() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connectorRetryDelay
}

func (s *Scanner) SetRateLimitSkipDelay(delay time.Duration) {
	if delay < 0 {
		delay = 24 * time.Hour
	}
	s.mu.Lock()
	s.rateLimitSkipDelay = delay
	s.mu.Unlock()
}

func (s *Scanner) RateLimitSkipDelay() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rateLimitSkipDelay
}

func (s *Scanner) SupportedBookmarks(ctx context.Context) (supported, unsupported int, err error) {
	const pageSize = 500
	for offset := 0; ; offset += pageSize {
		bookmarks, total, listErr := s.store.ListBookmarks(ctx, "", "", pageSize, offset)
		if listErr != nil {
			return 0, 0, listErr
		}
		for _, bookmark := range bookmarks {
			if _, ok := s.connectors[bookmark.Connector]; ok {
				supported++
			} else {
				unsupported++
			}
		}
		if offset+len(bookmarks) >= total || len(bookmarks) == 0 {
			break
		}
	}
	return supported, unsupported, nil
}

func (s *Scanner) UnsupportedSources(ctx context.Context) ([]model.ConnectorCount, error) {
	summary, err := s.store.Summary(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]model.ConnectorCount, 0)
	for _, source := range summary.ByConnector {
		if _, supported := s.connectors[source.ID]; !supported {
			result = append(result, source)
		}
	}
	return result, nil
}

func (s *Scanner) ListMangaChapters(ctx context.Context, bookmark model.Bookmark) ([]Chapter, error) {
	connector := s.connectors[bookmark.Connector]
	if connector == nil {
		return nil, fmt.Errorf("connector %q is not supported by the Go app", bookmark.Connector)
	}
	chapters, err := connector.ListChapters(ctx, s.clientFor(bookmark.Connector), bookmark)
	if err != nil {
		recordErr := s.store.RecordConnectorOutcome(ctx, bookmark.Connector, "error", connectorErrorCategory(err))
		if recordErr != nil {
			err = errors.Join(err, fmt.Errorf("record connector error: %w", recordErr))
		}
		return nil, err
	}
	if len(chapters) == 0 {
		if err := s.store.RecordConnectorOutcome(ctx, bookmark.Connector, "error", "returned no chapters"); err != nil {
			return nil, fmt.Errorf("record connector error for %s: %w", bookmark.Connector, err)
		}
		return chapters, nil
	}
	if err := s.store.RecordConnectorOutcome(ctx, bookmark.Connector, "ok", "OK"); err != nil {
		return nil, fmt.Errorf("record connector success for %s: %w", bookmark.Connector, err)
	}
	if err := s.updateMangaMetadata(ctx, bookmark, chapters); err != nil {
		return nil, fmt.Errorf("store manga metadata: %w", err)
	}
	for index := range chapters {
		chapters[index].Language = scannerChapterLanguage(bookmark, chapters[index])
	}
	if err := s.cacheChapterList(ctx, bookmark, chapters); err != nil {
		return nil, fmt.Errorf("cache chapter list: %w", err)
	}
	return chapters, nil
}

// RefreshBookmarkTags re-reads connector metadata and replaces only the
// bookmark's tags. It deliberately does not alter the saved title, chapter
// cache, download queue, or reading progress.
func (s *Scanner) RefreshBookmarkTags(ctx context.Context, bookmark model.Bookmark) ([]string, error) {
	connectorID := strings.ToLower(strings.TrimSpace(bookmark.Connector))
	if connectorID == "" || strings.TrimSpace(bookmark.MangaID) == "" {
		return nil, errors.New("connector and manga ID are required to refresh bookmark tags")
	}
	connector := s.connectors[connectorID]
	if connector == nil {
		return nil, fmt.Errorf("connector %q is not supported by the Go app", bookmark.Connector)
	}
	chapters, err := connector.ListChapters(ctx, s.clientFor(connectorID), bookmark)
	if err != nil {
		return nil, err
	}
	if len(chapters) == 0 {
		return nil, errors.New("source returned no chapters; bookmark tags were left unchanged")
	}
	tags := []string{}
	for _, chapter := range chapters {
		if len(chapter.MangaTags) > 0 {
			tags = append(tags, chapter.MangaTags...)
			break
		}
	}
	if err := s.store.UpdateBookmarkTags(ctx, connectorID, bookmark.MangaID, tags); err != nil {
		return nil, fmt.Errorf("update bookmark tags: %w", err)
	}
	return tags, nil
}

func (s *Scanner) updateMangaMetadata(ctx context.Context, bookmark model.Bookmark, chapters []Chapter) error {
	for _, chapter := range chapters {
		if chapter.MangaTitle == "" && len(chapter.MangaTags) == 0 {
			continue
		}
		return s.store.UpdateBookmarkMetadata(ctx, bookmark.Connector, bookmark.MangaID, chapter.MangaTitle, chapter.MangaTags)
	}
	return nil
}

func (s *Scanner) cacheChapterList(ctx context.Context, bookmark model.Bookmark, chapters []Chapter) error {
	entries := make([]model.CachedChapter, 0, len(chapters))
	for _, chapter := range chapters {
		if chapter.ID == "" || strings.TrimSpace(chapter.Title) == "" {
			continue
		}
		entries = append(entries, model.CachedChapter{ID: chapter.ID, Title: chapter.Title, Number: chapter.Number, Language: scannerChapterLanguage(bookmark, chapter)})
	}
	if len(entries) == 0 {
		return nil
	}
	return s.store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, entries)
}

func (s *Scanner) queueCachedChapters(ctx context.Context, bookmark model.Bookmark, status *model.ScanStatus) error {
	chapters, err := s.store.ListCachedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return fmt.Errorf("read cached chapter list: %w", err)
	}
	for _, cached := range chapters {
		state, _, found, err := s.store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, cached.ID, cached.Language)
		if err != nil {
			return fmt.Errorf("read cached chapter state: %w", err)
		}
		if found && state == "error" {
			continue
		}
		chapter := Chapter{ID: cached.ID, Title: cached.Title, Language: cached.Language}
		if err := s.queueChapter(ctx, bookmark, chapter, status); err != nil {
			return fmt.Errorf("queue cached chapter %s: %w", cached.ID, err)
		}
	}
	return nil
}

// QueueMangaChapters adds selected live English or Indonesian chapters to the
// persistent download queue without downloading them in the request handler.
func (s *Scanner) QueueMangaChapters(ctx context.Context, bookmark model.Bookmark, chapterIDs []string) (int, error) {
	if err := s.rejectDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
		return 0, err
	}
	if len(chapterIDs) == 0 {
		return 0, nil
	}
	selected := make(map[string]struct{}, len(chapterIDs))
	for _, id := range chapterIDs {
		if id = strings.TrimSpace(id); id != "" {
			selected[id] = struct{}{}
		}
	}
	if len(selected) == 0 {
		return 0, nil
	}
	chapters, err := s.ListMangaChapters(ctx, bookmark)
	if err != nil {
		return 0, err
	}
	return s.queueSelectedMangaChapters(ctx, bookmark, chapters, selected)
}

// QueueAllMangaChapters adds every supported live chapter to the persistent
// queue and returns both the queued count and the source's chapter count.
func (s *Scanner) QueueAllMangaChapters(ctx context.Context, bookmark model.Bookmark) (queued, total int, err error) {
	if err := s.rejectDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
		return 0, 0, err
	}
	chapters, err := s.ListMangaChapters(ctx, bookmark)
	if err != nil {
		return 0, 0, err
	}
	selected := make(map[string]struct{}, len(chapters))
	for _, chapter := range chapters {
		if chapter.ID != "" {
			selected[chapter.ID] = struct{}{}
		}
	}
	queued, err = s.queueSelectedMangaChapters(ctx, bookmark, chapters, selected)
	return queued, len(chapters), err
}

func (s *Scanner) queueSelectedMangaChapters(ctx context.Context, bookmark model.Bookmark, chapters []Chapter, selected map[string]struct{}) (int, error) {
	if err := s.rejectDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
		return 0, err
	}
	canonicalTitle, canonicalErr := s.store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if canonicalErr != nil && !errors.Is(canonicalErr, sql.ErrNoRows) {
		return 0, fmt.Errorf("read canonical title for queue deduplication: %w", canonicalErr)
	}
	lockKey := titleOperationKey(bookmark.Connector, bookmark.MangaID)
	if canonicalTitle.ID != "" {
		lockKey = titleOperationKey("canonical-queue", canonicalTitle.ID)
	}
	unlock := s.titleLocks.acquire(lockKey, true)
	defer unlock()
	coverage, err := s.store.ListCanonicalChapterCoverage(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return 0, fmt.Errorf("read canonical chapter coverage: %w", err)
	}
	queued := 0
	for _, chapter := range chapters {
		if _, ok := selected[chapter.ID]; !ok {
			continue
		}
		language := chapter.Language
		if (language != "en" && language != "id") || chapter.ID == "" || strings.TrimSpace(chapter.Title) == "" {
			continue
		}
		titleKey := ChapterTitleKey(chapter.Title, language)
		if titleKey == "" {
			continue
		}
		state, path, found, err := s.store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, language)
		if err != nil {
			return queued, fmt.Errorf("read chapter state: %w", err)
		}
		if found && (state == "queued" || state == "downloading") {
			continue
		}
		usable, err := s.hasUsableDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey, path)
		if err != nil {
			return queued, fmt.Errorf("check local chapter: %w", err)
		}
		if usable {
			continue
		}
		recovered, err := s.recoverExistingChapterArchive(ctx, bookmark, chapter, titleKey)
		if err != nil {
			return queued, fmt.Errorf("recover existing chapter %q: %w", chapter.Title, err)
		}
		if recovered {
			continue
		}
		covered, err := coveredByCanonicalChapter(chapter, language, coverage)
		if err != nil {
			return queued, err
		}
		if covered {
			continue
		}
		if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, language, "queued", "", ""); err != nil {
			return queued, fmt.Errorf("queue chapter %q: %w", chapter.Title, err)
		}
		coverage = append(coverage, model.CanonicalChapterCoverage{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey,
			Title: chapter.Title, Language: language, State: "queued",
		})
		queued++
	}
	return queued, nil
}

func (s *Scanner) hasUsableDownloadedChapter(ctx context.Context, connector, mangaID, titleKey, queuePath string) (bool, error) {
	paths := []string{queuePath}
	existing, err := s.store.GetDownloadedChapter(ctx, connector, mangaID, titleKey)
	if err == nil {
		paths = append(paths, existing.Path)
	} else if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		pages, countErr := existingChapterPageCount(path)
		if countErr != nil {
			return false, countErr
		}
		if pages > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *Scanner) recoverExistingChapterArchive(ctx context.Context, bookmark model.Bookmark, chapter Chapter, titleKey string) (bool, error) {
	if s.store == nil {
		return false, errors.New("library store is unavailable")
	}
	canonical, err := s.store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return false, fmt.Errorf("resolve canonical title storage: %w", err)
	}
	directory := CanonicalTitleSourceDirectory(s.downloadDir, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, chapter.Language)
	chapterNames := []string{chapter.Title, safeComponent(bookmark.Title) + " " + safeComponent(chapter.Title)}
	seen := make(map[string]struct{}, len(chapterNames))
	for _, chapterName := range chapterNames {
		fileName, err := chapterArchiveFilename(chapterName, s.chapterFormat)
		if err != nil {
			return false, err
		}
		path := filepath.Join(directory, fileName)
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		pageCount, err := existingChapterPageCount(path)
		if err != nil {
			return false, fmt.Errorf("inspect %q: %w", path, err)
		}
		if pageCount < 1 {
			continue
		}
		item := model.ExistingChapter{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey,
			Title: chapter.Title, Path: path, PageCount: pageCount,
		}
		if err := s.store.RecordDownloadedChapter(ctx, item); err != nil {
			return false, fmt.Errorf("record %q: %w", path, err)
		}
		s.notifyDownloadedChapter(item)
		if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "downloaded", path, ""); err != nil {
			return false, fmt.Errorf("save recovered chapter state: %w", err)
		}
		return true, nil
	}
	return false, nil
}

func existingChapterPageCount(path string) (int, error) {
	if path == "" {
		return 0, nil
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	pages, err := CountValidatedCBZPages(path)
	if errors.Is(err, zip.ErrFormat) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return pages, nil
}

// PreviewMangaChapter returns a connector's live page list for the local reader.
func (s *Scanner) PreviewMangaChapter(ctx context.Context, bookmark model.Bookmark, chapterID string) (Chapter, []Page, error) {
	if chapterID == "" {
		return Chapter{}, nil, errors.New("chapter ID is required")
	}
	connector := s.connectors[bookmark.Connector]
	if connector == nil {
		return Chapter{}, nil, fmt.Errorf("connector %q is not supported by the Go app", bookmark.Connector)
	}
	chapters, err := s.ListMangaChapters(ctx, bookmark)
	if err != nil {
		return Chapter{}, nil, err
	}
	for _, chapter := range chapters {
		if chapter.ID != chapterID {
			continue
		}
		pages, err := connector.ListPages(ctx, s.clientFor(bookmark.Connector), chapter)
		if err != nil {
			return Chapter{}, nil, fmt.Errorf("list pages for %s: %w", chapter.Title, err)
		}
		if len(pages) == 0 {
			return Chapter{}, nil, errors.New("chapter has no pages")
		}
		if len(pages) > 1000 {
			return Chapter{}, nil, fmt.Errorf("refusing chapter with %d pages", len(pages))
		}
		return chapter, pages, nil
	}
	return Chapter{}, nil, errors.New("chapter is no longer available from the connector")
}

func (s *Scanner) FetchPreviewPage(ctx context.Context, connector string, page Page) ([]byte, string, error) {
	if strings.TrimSpace(page.URL) == "" {
		return nil, "", errors.New("preview page URL is empty")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, page.URL, nil)
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("User-Agent", browserUserAgent)
	request.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
	if page.Referer != "" {
		request.Header.Set("Referer", page.Referer)
	}
	client := s.clientFor(connector)
	response, err := client.Do(request)
	if err != nil {
		return nil, "", fmt.Errorf("request preview page from %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, "", fmt.Errorf("preview page from %s returned HTTP %d", request.URL.Host, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 80<<20+1))
	if err != nil {
		return nil, "", fmt.Errorf("read preview page from %s: %w", request.URL.Host, err)
	}
	if len(data) > 80<<20 {
		return nil, "", errors.New("preview page exceeds the 80 MiB reader limit")
	}
	contentType, _, typeErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if typeErr != nil || !strings.HasPrefix(contentType, "image/") {
		contentType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(contentType, "image/") {
		return nil, "", fmt.Errorf("preview source returned %s instead of an image", contentType)
	}
	return data, contentType, nil
}

// FetchMangaCoverImage loads the first page of a title's first chapter, or a
// specific chapter when chapterID is provided. It prefers a matching local
// archive, then falls back to the source. Bookmark covers can use the earliest
// local chapter when the source no longer exposes page data. It deliberately
// avoids ListMangaChapters so rendering a cover cannot rewrite bookmark
// metadata, chapter caches, or reading progress.
func (s *Scanner) FetchMangaCoverImage(ctx context.Context, bookmark model.Bookmark, chapterID string) ([]byte, error) {
	return s.FetchMangaChapterCoverImage(ctx, bookmark, chapterID, "")
}

// FetchMangaChapterCoverImage loads the first page of one chapter, identified
// by its source ID or stable title key. With neither identity it loads the
// title-level cover from the naturally earliest chapter.
func (s *Scanner) FetchMangaChapterCoverImage(ctx context.Context, bookmark model.Bookmark, chapterID, titleKey string) ([]byte, error) {
	connectorID := strings.ToLower(strings.TrimSpace(bookmark.Connector))
	chapterID = strings.TrimSpace(chapterID)
	titleKey = strings.TrimSpace(titleKey)
	if connectorID == "" || strings.TrimSpace(bookmark.MangaID) == "" {
		return nil, errors.New("connector and manga ID are required to load a cover")
	}
	if s.store == nil {
		return nil, errors.New("bookmark store is unavailable")
	}
	if titleKey != "" {
		if data, err := s.fetchDownloadedChapterCoverByTitleKey(ctx, bookmark, titleKey); err == nil {
			return data, nil
		} else if !errors.Is(err, ErrNoDownloadedChapterCover) {
			return nil, err
		}
	}

	cached, err := s.store.ListCachedChapters(ctx, connectorID, bookmark.MangaID)
	if err != nil {
		return nil, fmt.Errorf("load cached chapters: %w", err)
	}
	cachedChapters := make([]Chapter, 0, len(cached))
	for _, item := range cached {
		cachedChapters = append(cachedChapters, Chapter{ID: item.ID, Title: item.Title, Language: item.Language})
	}
	if cachedChapter, found := findSpecificCoverChapter(cachedChapters, chapterID, titleKey, bookmark); found {
		if data, err := s.fetchDownloadedChapterCover(ctx, bookmark, cachedChapter); err == nil {
			return data, nil
		}
	}
	if chapterID == "" && titleKey == "" && len(cachedChapters) > 0 {
		if firstCached, found := findCoverChapter(cachedChapters, "", bookmark); found {
			if data, err := s.fetchDownloadedChapterCover(ctx, bookmark, firstCached); err == nil {
				return data, nil
			}
		}
	}

	connector := s.connectors[connectorID]
	if connector == nil {
		if chapterID == "" && titleKey == "" {
			if data, err := s.FetchDownloadedMangaCoverImage(ctx, bookmark); err == nil {
				return data, nil
			}
		}
		return nil, fmt.Errorf("connector %q is not supported by the Go app", bookmark.Connector)
	}

	chapter := Chapter{}
	found := false
	if chapterID != "" || titleKey != "" {
		chapter, found = findSpecificCoverChapter(cachedChapters, chapterID, titleKey, bookmark)
	}
	if !found {
		liveChapters, err := connector.ListChapters(ctx, s.clientFor(connectorID), bookmark)
		if err != nil {
			listErr := fmt.Errorf("list chapters for cover: %w", err)
			if chapterID == "" && titleKey == "" {
				return s.fallbackDownloadedMangaCover(ctx, bookmark, listErr)
			}
			return nil, listErr
		}
		chapter, found = findSpecificCoverChapter(liveChapters, chapterID, titleKey, bookmark)
		if chapterID == "" && titleKey == "" {
			chapter, found = findCoverChapter(liveChapters, "", bookmark)
		}
	}
	if !found {
		if chapterID != "" || titleKey != "" {
			return nil, errors.New("requested chapter is no longer available from the connector")
		}
		return s.fallbackDownloadedMangaCover(ctx, bookmark, errors.New("no chapters are available for this title"))
	}
	if data, err := s.fetchDownloadedChapterCover(ctx, bookmark, chapter); err == nil {
		return data, nil
	}

	pages, err := connector.ListPages(ctx, s.clientFor(connectorID), chapter)
	if err != nil {
		pageErr := fmt.Errorf("list first page for %s: %w", chapter.Title, err)
		if chapterID == "" && titleKey == "" {
			return s.fallbackDownloadedMangaCover(ctx, bookmark, pageErr)
		}
		return nil, pageErr
	}
	if len(pages) == 0 {
		pageErr := fmt.Errorf("chapter %q has no pages", chapter.Title)
		if chapterID == "" && titleKey == "" {
			return s.fallbackDownloadedMangaCover(ctx, bookmark, pageErr)
		}
		return nil, pageErr
	}
	adSignatures, err := s.confirmedAdImageSignatures(ctx)
	if err != nil {
		return nil, fmt.Errorf("load confirmed ad image signatures for cover: %w", err)
	}
	for index, page := range pages {
		data, _, err := s.FetchPreviewPage(ctx, connectorID, page)
		if err != nil {
			pageErr := fmt.Errorf("fetch page %d for %s: %w", index+1, chapter.Title, err)
			if chapterID == "" && titleKey == "" {
				return s.fallbackDownloadedMangaCover(ctx, bookmark, pageErr)
			}
			return nil, pageErr
		}
		if _, confirmedAd := confirmedAdImageMatch(data, adSignatures); confirmedAd {
			continue
		}
		return data, nil
	}
	return nil, fmt.Errorf("all %d cover pages matched confirmed advertisement images", len(pages))
}

func (s *Scanner) fallbackDownloadedMangaCover(ctx context.Context, bookmark model.Bookmark, sourceErr error) ([]byte, error) {
	data, err := s.FetchDownloadedMangaCoverImage(ctx, bookmark)
	if err == nil {
		return data, nil
	}
	if errors.Is(err, ErrNoDownloadedChapterCover) {
		return nil, sourceErr
	}
	return nil, fmt.Errorf("%w; downloaded-cover fallback: %v", sourceErr, err)
}

func findCoverChapter(chapters []Chapter, chapterID string, bookmark model.Bookmark) (Chapter, bool) {
	if chapterID != "" {
		for _, chapter := range chapters {
			if chapter.ID == chapterID {
				return chapter, true
			}
		}
		return Chapter{}, false
	}
	if len(chapters) == 0 {
		return Chapter{}, false
	}
	sort.SliceStable(chapters, func(i, j int) bool {
		if comparison := model.CompareChapterTitles(chapters[i].Title, chapters[j].Title); comparison != 0 {
			return comparison < 0
		}
		leftLanguage := coverLanguagePriority(scannerChapterLanguage(bookmark, chapters[i]))
		rightLanguage := coverLanguagePriority(scannerChapterLanguage(bookmark, chapters[j]))
		if leftLanguage != rightLanguage {
			return leftLanguage < rightLanguage
		}
		return chapters[i].ID < chapters[j].ID
	})
	return chapters[0], true
}

func findSpecificCoverChapter(chapters []Chapter, chapterID, titleKey string, bookmark model.Bookmark) (Chapter, bool) {
	if chapterID != "" {
		return findCoverChapter(chapters, chapterID, bookmark)
	}
	if titleKey != "" {
		for _, chapter := range chapters {
			if ChapterTitleKey(chapter.Title, chapter.Language) == titleKey {
				return chapter, true
			}
		}
	}
	return Chapter{}, false
}

func coverLanguagePriority(language string) int {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "en", "english":
		return 0
	case "id", "indonesian":
		return 1
	default:
		return 2
	}
}

func (s *Scanner) DownloadMangaChapter(ctx context.Context, bookmark model.Bookmark, chapterID string) (model.DownloadedChapter, error) {
	if err := s.rejectDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
		return model.DownloadedChapter{}, err
	}
	chapters, err := s.ListMangaChapters(ctx, bookmark)
	if err != nil {
		return model.DownloadedChapter{}, err
	}
	for _, chapter := range chapters {
		if chapter.ID != chapterID {
			continue
		}
		if chapter.Language != "en" && chapter.Language != "id" {
			return model.DownloadedChapter{}, fmt.Errorf("manual chapter downloads support English and Indonesian only")
		}
		titleKey := ChapterTitleKey(chapter.Title, chapter.Language)
		if titleKey == "" {
			return model.DownloadedChapter{}, errors.New("chapter title cannot be normalized")
		}
		if err := s.downloadChapter(ctx, s.connectors[bookmark.Connector], bookmark, chapter, titleKey); err != nil {
			if isAllConfirmedAdPagesError(err) {
				if saveErr := s.store.SaveChapter(context.Background(), bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "skipped", "", shortError(err)); saveErr != nil {
					return model.DownloadedChapter{}, fmt.Errorf("mark ad-only chapter skipped: %w", saveErr)
				}
				return model.DownloadedChapter{}, err
			}
			_ = s.store.SaveChapter(context.Background(), bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "error", "", shortError(err))
			_ = s.store.RecordConnectorOutcome(context.Background(), bookmark.Connector, "error", connectorErrorCategory(err))
			return model.DownloadedChapter{}, err
		}
		return s.store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
	}
	return model.DownloadedChapter{}, errors.New("chapter is no longer available from the connector")
}

// Start begins one persisted scan in the background. A second click while it is
// running returns started=false instead of launching a duplicate worker.
func (s *Scanner) Start() (started bool, err error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return false, nil
	}
	s.running = true
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total := 0
	if _, total, err = s.store.ListBookmarks(ctx, "", "", 1, 0); err == nil {
		var supported, unsupported int
		supported, unsupported, err = s.SupportedBookmarks(ctx)
		if err == nil {
			err = s.persist(ctx, model.ScanStatus{State: "running", Total: total, Supported: supported, Unsupported: unsupported, StartedAt: time.Now().UTC()})
		}
	}
	cancel()
	if err != nil {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		return false, err
	}
	s.StartQueueWorker()
	go func() {
		defer func() {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}()
		if runErr := s.run(context.Background(), false); runErr != nil {
			_ = s.setTerminalError(runErr)
		}
	}()
	return true, nil
}

func (s *Scanner) Run(ctx context.Context) error {
	return s.run(ctx, true)
}

func (s *Scanner) run(ctx context.Context, drainQueue bool) error {
	if s.downloadDir == "" {
		return errors.New("download directory is not configured")
	}
	retryDelay := s.ConnectorRetryDelay()
	rateLimitSkipDelay := s.RateLimitSkipDelay()
	status := model.ScanStatus{State: "running", StartedAt: time.Now().UTC()}
	if _, total, err := s.store.ListBookmarks(ctx, "", "", 1, 0); err != nil {
		return err
	} else {
		status.Total = total
	}
	supported, unsupported, err := s.SupportedBookmarks(ctx)
	if err != nil {
		return err
	}
	status.Supported = supported
	status.Unsupported = unsupported
	if err := s.persist(ctx, status); err != nil {
		return err
	}
	cooldowns := map[string]time.Time{}
	if retryDelay > 0 {
		cooldowns, err = s.store.ActiveConnectorCooldowns(ctx, time.Now().UTC())
		if err != nil {
			return fmt.Errorf("read connector retry cooldowns: %w", err)
		}
	}
	recentAttempts := make(map[string]struct{})
	if rateLimitSkipDelay > 0 {
		attempts, err := s.store.RecentBookmarkScanAttempts(ctx, time.Now().UTC().Add(-rateLimitSkipDelay))
		if err != nil {
			return fmt.Errorf("read recent bookmark scan attempts: %w", err)
		}
		for _, attempt := range attempts {
			recentAttempts[attempt.Connector+"\x00"+attempt.MangaID] = struct{}{}
		}
	}
	connectorResults := make(map[string]*connectorScanSummary)

	const pageSize = 100
	for offset := 0; offset < status.Total; offset += pageSize {
		bookmarks, _, err := s.store.ListBookmarks(ctx, "", "", pageSize, offset)
		if err != nil {
			status.Errors++
			status.LastError = shortError(err)
			continue
		}
		for _, bookmark := range bookmarks {
			if err := ctx.Err(); err != nil {
				status.State = "cancelled"
				status.LastError = shortError(err)
				_ = s.persist(context.Background(), status)
				return err
			}
			connector := s.connectors[bookmark.Connector]
			skipNHentaiRecheck := false
			if connector != nil && strings.EqualFold(bookmark.Connector, "nhentai") {
				downloaded, checkErr := s.hasDownloadedNHentaiOneshot(ctx, bookmark.MangaID)
				if checkErr != nil {
					status.Errors++
					status.LastError = shortError(fmt.Errorf("check downloaded nHentai one-shot for %s: %w", bookmark.Title, checkErr))
				} else if downloaded {
					status.OneshotSkipped++
					skipNHentaiRecheck = true
				}
			}
			if connector != nil && !skipNHentaiRecheck {
				if until, coolingDown := cooldowns[bookmark.Connector]; coolingDown && time.Now().Before(until) {
					status.Deferred++
				} else if _, recentlyChecked := recentAttempts[bookmark.Connector+"\x00"+bookmark.MangaID]; rateLimitSkipDelay > 0 && recentlyChecked {
					status.RateLimitSkipped++
					if err := s.queueCachedChapters(ctx, bookmark, &status); err != nil {
						status.Errors++
						status.LastError = shortError(fmt.Errorf("queue cached chapters for %s: %w", bookmark.Title, err))
					}
				} else {
					result := connectorResults[bookmark.Connector]
					if result == nil {
						result = &connectorScanSummary{}
						connectorResults[bookmark.Connector] = result
					}
					result.attempted++
					connectorOK, scanErr := s.scanBookmark(ctx, connector, bookmark, &status)
					if rateLimitSkipDelay > 0 {
						if attemptErr := s.store.RecordBookmarkScanAttempt(ctx, bookmark.Connector, bookmark.MangaID, time.Now().UTC()); attemptErr != nil {
							status.Errors++
							status.LastError = shortError(fmt.Errorf("record scan attempt for %s: %w", bookmark.Title, attemptErr))
						}
					}
					if !connectorOK {
						result.failed++
						result.lastError = connectorErrorCategory(scanErr)
					}
					if scanErr != nil {
						status.Errors++
						status.LastError = shortError(scanErr)
					}
				}
			}
			status.Checked++
			if err := s.persist(ctx, status); err != nil {
				return err
			}
		}
	}
	if retryDelay > 0 {
		for connector, result := range connectorResults {
			if result.attempted == 0 {
				continue
			}
			if result.failed == result.attempted {
				until := time.Now().UTC().Add(retryDelay)
				if err := s.store.SetConnectorCooldown(ctx, connector, until, result.lastError); err != nil {
					status.Errors++
					status.LastError = shortError(fmt.Errorf("set retry cooldown for %s: %w", connector, err))
				}
			} else if err := s.store.ClearConnectorCooldown(ctx, connector); err != nil {
				status.Errors++
				status.LastError = shortError(fmt.Errorf("clear retry cooldown for %s: %w", connector, err))
			}
		}
	}
	if drainQueue {
		if err := s.processDownloadQueue(ctx, &status); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				status.State = "cancelled"
				status.LastError = shortError(err)
				_ = s.persist(context.Background(), status)
				return err
			}
			status.Errors++
			status.LastError = shortError(err)
		}
	}
	status.State = "complete"
	if status.Errors > 0 {
		status.State = "complete_with_errors"
	}
	return s.persist(ctx, status)
}

func (s *Scanner) startDownloadQueueWorker(ctx context.Context) {
	s.mu.Lock()
	if s.queueWorkerRunning {
		s.mu.Unlock()
		return
	}
	s.queueWorkerRunning = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.queueWorkerRunning = false
			s.mu.Unlock()
		}()
		completed := make(chan struct{}, model.MaxMaxConcurrentDownloads)
		active := 0
		for {
			limit := s.MaxConcurrentDownloads()
			claimFailed := false
			for active < limit {
				item, found, err := s.claimQueuedChapter(ctx)
				if err != nil {
					claimFailed = true
					break
				}
				if !found {
					break
				}
				active++
				go func(item model.ChapterQueueItem) {
					_ = s.processClaimedQueueChapter(ctx, item, nil)
					s.releaseQueueSource(item.Connector)
					completed <- struct{}{}
				}(item)
			}
			delay := time.Second
			if claimFailed {
				delay = 2 * time.Second
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-completed:
				active--
				timer.Stop()
			case <-s.queueWake:
				timer.Stop()
			case <-timer.C:
			}
		}
	}()
}

func waitForQueue(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Scanner) processDownloadQueue(ctx context.Context, status *model.ScanStatus) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, found, err := s.claimQueuedChapter(ctx)
		if err != nil {
			return fmt.Errorf("read download queue: %w", err)
		}
		if !found {
			return nil
		}
		processErr := s.processClaimedQueueChapter(ctx, item, status)
		s.releaseQueueSource(item.Connector)
		if processErr != nil {
			return processErr
		}
	}
}

func (s *Scanner) claimQueuedChapter(ctx context.Context) (model.ChapterQueueItem, bool, error) {
	s.queueCursorMu.Lock()
	defer s.queueCursorMu.Unlock()
	active := make([]string, 0, len(s.activeQueueSources))
	for connector := range s.activeQueueSources {
		active = append(active, connector)
	}
	sort.Strings(active)
	item, found, err := s.store.ClaimNextQueuedChapterAfter(ctx, s.lastQueueConnector, active)
	if err != nil || !found {
		return item, found, err
	}
	s.lastQueueConnector = item.Connector
	s.activeQueueSources[item.Connector] = struct{}{}
	return item, true, nil
}

func (s *Scanner) releaseQueueSource(connector string) {
	s.queueCursorMu.Lock()
	delete(s.activeQueueSources, connector)
	s.queueCursorMu.Unlock()
	s.wakeQueueWorker()
}

func (s *Scanner) processClaimedQueueChapter(ctx context.Context, item model.ChapterQueueItem, status *model.ScanStatus) error {
	bookmark, err := s.store.GetBookmark(ctx, item.Connector, item.MangaID)
	if err != nil {
		return s.recordClaimedQueueFailure(ctx, item, status, fmt.Errorf("load queued manga %s: %w", item.MangaTitle, err))
	}
	connector := s.connectors[item.Connector]
	if connector == nil {
		return s.recordClaimedQueueFailure(ctx, item, status, fmt.Errorf("connector %q is not supported by the Go app", item.Connector))
	}
	chapter := Chapter{ID: item.ChapterID, Title: item.Title, Language: item.Language}
	titleKey := ChapterTitleKey(item.Title, item.Language)
	if titleKey == "" {
		return s.recordClaimedQueueFailure(ctx, item, status, errors.New("queued chapter title cannot be normalized"))
	}
	if err := s.downloadChapter(ctx, connector, bookmark, chapter, titleKey); err != nil {
		if isAllConfirmedAdPagesError(err) {
			if saveErr := s.store.SaveChapter(ctx, item.Connector, item.MangaID, item.ChapterID, item.Title, item.Language, "skipped", "", shortError(err)); saveErr != nil {
				return fmt.Errorf("mark ad-only queued chapter skipped: %w", saveErr)
			}
			return nil
		}
		return s.recordClaimedQueueFailure(ctx, item, status, err)
	}
	downloaded, err := s.store.GetDownloadedChapter(ctx, item.Connector, item.MangaID, titleKey)
	if err != nil {
		return s.recordClaimedQueueFailure(ctx, item, status, fmt.Errorf("find downloaded queued chapter: %w", err))
	}
	if err := s.store.SaveChapter(ctx, item.Connector, item.MangaID, item.ChapterID, item.Title, item.Language, "downloaded", downloaded.Path, ""); err != nil {
		return fmt.Errorf("mark queued chapter downloaded: %w", err)
	}
	if status != nil {
		if err := s.persist(ctx, *status); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner) recordClaimedQueueFailure(ctx context.Context, item model.ChapterQueueItem, status *model.ScanStatus, failure error) error {
	if err := s.failQueuedChapter(ctx, item, failure); err != nil {
		return err
	}
	return s.recordQueueIssue(ctx, status, failure)
}

func (s *Scanner) failQueuedChapter(ctx context.Context, item model.ChapterQueueItem, failure error) error {
	if err := s.store.SaveChapter(ctx, item.Connector, item.MangaID, item.ChapterID, item.Title, item.Language, "error", "", shortError(failure)); err != nil {
		return fmt.Errorf("save queued chapter failure: %w", err)
	}
	if err := s.store.RecordConnectorOutcome(ctx, item.Connector, "error", connectorErrorCategory(failure)); err != nil {
		return fmt.Errorf("record queued chapter failure: %w", err)
	}
	return nil
}

func (s *Scanner) recordQueueIssue(ctx context.Context, status *model.ScanStatus, failure error) error {
	if status == nil {
		return nil
	}
	status.Errors++
	status.LastError = shortError(failure)
	return s.persist(ctx, *status)
}

func (s *Scanner) hasDownloadedNHentaiOneshot(ctx context.Context, mangaID string) (bool, error) {
	// A downloaded chapter record only counts when its archive still exists.
	// nHentai galleries have exactly one chapter, so any verified local chapter
	// for this gallery means its Oneshot is complete and needs no source recheck.
	chapters, err := s.store.ListDownloadedChapters(ctx, "nhentai", mangaID)
	if err != nil {
		return false, err
	}
	return len(chapters) > 0, nil
}

func (s *Scanner) scanBookmark(ctx context.Context, connector Connector, bookmark model.Bookmark, status *model.ScanStatus) (bool, error) {
	if err := s.rejectDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
		var deletedErr *model.DeletedTitleError
		if errors.As(err, &deletedErr) {
			return false, nil
		}
		return false, err
	}
	chapters, err := connector.ListChapters(ctx, s.clientFor(bookmark.Connector), bookmark)
	if err != nil {
		category := connectorErrorCategory(err)
		recordErr := s.store.RecordConnectorOutcome(ctx, bookmark.Connector, "error", category)
		wrapped := fmt.Errorf("%s / %s: list chapters: %w", bookmark.Connector, bookmark.Title, err)
		if recordErr != nil {
			wrapped = errors.Join(wrapped, fmt.Errorf("record connector error: %w", recordErr))
		}
		return false, wrapped
	}
	if metadataErr := s.updateMangaMetadata(ctx, bookmark, chapters); metadataErr != nil {
		return false, fmt.Errorf("%s / %s: update title metadata: %w", bookmark.Connector, bookmark.Title, metadataErr)
	}
	if len(chapters) == 0 {
		err := errors.New("source returned no chapters")
		recordErr := s.store.RecordConnectorOutcome(ctx, bookmark.Connector, "error", "returned no chapters")
		wrapped := fmt.Errorf("%s / %s: %w", bookmark.Connector, bookmark.Title, err)
		if recordErr != nil {
			wrapped = errors.Join(wrapped, fmt.Errorf("record connector error: %w", recordErr))
		}
		return false, wrapped
	}
	if err := s.store.RecordConnectorOutcome(ctx, bookmark.Connector, "ok", "OK"); err != nil {
		return true, fmt.Errorf("record connector success for %s: %w", bookmark.Connector, err)
	}
	if err := s.cacheChapterList(ctx, bookmark, chapters); err != nil {
		return true, fmt.Errorf("cache chapter list: %w", err)
	}
	baselined, err := s.store.HasBookmarkBaseline(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return true, fmt.Errorf("check chapter baseline: %w", err)
	}
	if !baselined {
		for _, chapter := range chapters {
			if err := s.queueChapter(ctx, bookmark, chapter, status); err != nil {
				return true, err
			}
		}
		if err := s.store.MarkBookmarkBaseline(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
			return true, fmt.Errorf("mark bookmark baseline: %w", err)
		}
		return true, nil
	}
	for _, chapter := range chapters {
		if err := s.queueChapter(ctx, bookmark, chapter, status); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (s *Scanner) queueChapter(ctx context.Context, bookmark model.Bookmark, chapter Chapter, status *model.ScanStatus) error {
	language := scannerChapterLanguage(bookmark, chapter)
	if (language != "en" && language != "id") || chapter.ID == "" || strings.TrimSpace(chapter.Title) == "" {
		return nil
	}
	chapter.Language = language
	titleKey := ChapterTitleKey(chapter.Title, language)
	if titleKey == "" {
		return nil
	}
	state, path, found, err := s.store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, language)
	if err != nil {
		return fmt.Errorf("read chapter state: %w", err)
	}
	if found && (state == "queued" || state == "downloading" || state == "skipped") {
		return nil
	}
	usable, err := s.hasUsableDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey, path)
	if err != nil {
		return fmt.Errorf("check local chapter: %w", err)
	}
	if usable {
		return nil
	}
	if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, language, "queued", "", ""); err != nil {
		return fmt.Errorf("queue chapter: %w", err)
	}
	status.Queued++
	return s.persist(ctx, *status)
}

// ConnectorErrorCategory returns the stable error label recorded for a connector failure.
func ConnectorErrorCategory(err error) string {
	return connectorErrorCategory(err)
}

func connectorErrorCategory(err error) string {
	if err == nil {
		return "unknown error"
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "received an html page instead of json") {
		return "HTML challenge or block page"
	}
	switch {
	case strings.Contains(message, "unknown authority"):
		return "tls: certificate signed by unknown authority"
	case strings.Contains(message, "decode"):
		return "decode response error"
	case strings.Contains(message, "no such host"):
		return "no such host"
	case strings.Contains(message, "no chapters"):
		return "returned no chapters"
	case strings.Contains(message, "no page images found"):
		return "no page images found"
	case strings.Contains(message, "did not return image url"):
		return "page image URL missing"
	case strings.Contains(message, "timeout"), strings.Contains(message, "timed out"):
		return "timeout"
	}
	if match := connectorHTTPStatus.FindStringSubmatch(message); len(match) == 2 {
		return "HTTP status " + match[1]
	}
	category := strings.Join(strings.Fields(strings.TrimSpace(err.Error())), " ")
	if len(category) > 120 {
		category = category[:120]
	}
	if category == "" {
		return "unknown error"
	}
	return category
}

func scannerChapterLanguage(bookmark model.Bookmark, chapter Chapter) string {
	rawLanguage := strings.ToLower(strings.TrimSpace(chapter.Language))
	language := normalizeLanguage(chapter.Language)
	if bookmark.Connector == "nhentai" && language == "" && (rawLanguage == "" || rawLanguage == "other" || rawLanguage == "unknown") {
		for _, tag := range append(append([]string(nil), chapter.MangaTags...), bookmark.Tags...) {
			switch strings.ToLower(strings.TrimSpace(tag)) {
			case "english":
				return "en"
			case "indonesian", "bahasa indonesia":
				return "id"
			}
		}
	}
	if rawLanguage == "" && bookmark.Connector != "mangadex" {
		language = "en"
	}
	return language
}

func (s *Scanner) downloadChapter(ctx context.Context, connector Connector, bookmark model.Bookmark, chapter Chapter, titleKey string) error {
	unlock := s.titleLocks.acquire(titleOperationKey(bookmark.Connector, bookmark.MangaID), false)
	defer unlock()
	if err := s.rejectDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
		return err
	}
	_, queuePath, _, err := s.store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Language)
	if err != nil {
		return fmt.Errorf("read chapter state: %w", err)
	}
	if usable, err := s.hasUsableDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey, queuePath); err != nil {
		return fmt.Errorf("check local chapter: %w", err)
	} else if usable {
		return nil
	}
	recovered, err := s.recoverExistingChapterArchive(ctx, bookmark, chapter, titleKey)
	if err != nil {
		return fmt.Errorf("recover existing chapter archive: %w", err)
	}
	if recovered {
		return nil
	}
	if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "downloading", "", ""); err != nil {
		return err
	}
	progress := DownloadProgress{
		Active: true, Connector: bookmark.Connector, MangaID: bookmark.MangaID, MangaTitle: bookmark.Title,
		ChapterID: chapter.ID, ChapterTitle: chapter.Title, Language: chapter.Language,
		Phase: "listing pages", StartedAt: time.Now().UTC(),
	}
	s.setDownloadProgress(progress)
	defer s.clearDownloadProgress(progress)
	client := s.clientFor(bookmark.Connector)
	pages, err := connector.ListPages(ctx, client, chapter)
	if err != nil {
		return fmt.Errorf("list pages for %s: %w", chapter.Title, err)
	}
	if len(pages) == 0 {
		return fmt.Errorf("no page images found for %s", chapter.Title)
	}
	if len(pages) > 1000 {
		return fmt.Errorf("refusing chapter with %d pages", len(pages))
	}
	progress.Phase = "downloading pages"
	progress.PagesTotal = len(pages)
	s.setDownloadProgress(progress)
	directory := s.downloadDir
	if s.store == nil {
		return fmt.Errorf("resolve canonical title storage: library store is unavailable")
	}
	canonical, err := s.store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return fmt.Errorf("resolve canonical title storage: %w", err)
	}
	directory = CanonicalTitleSourceDirectory(directory, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, chapter.Language)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create manga directory: %w", err)
	}
	chapterName := safeComponent(chapter.Title)
	if chapterName == "" {
		chapterName = "Chapter " + chapter.ID
	}
	fileName, err := chapterArchiveFilename(chapterName, s.chapterFormat)
	if err != nil {
		return fmt.Errorf("build chapter archive filename: %w", err)
	}
	output := filepath.Join(directory, fileName)
	absoluteOutput, err := filepath.Abs(output)
	if err != nil {
		return fmt.Errorf("resolve chapter output path: %w", err)
	}
	unlockFile := s.fileLocks.acquire(filepath.Clean(absoluteOutput), false)
	defer unlockFile()
	if pathExists(output) {
		pageCount, countErr := existingChapterPageCount(output)
		if countErr != nil {
			return fmt.Errorf("inspect existing chapter archive: %w", countErr)
		}
		if pageCount > 0 {
			item := model.ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: chapter.Title, Path: output, PageCount: pageCount}
			if err := s.store.RecordDownloadedChapter(ctx, item); err != nil {
				return err
			}
			s.notifyDownloadedChapter(item)
			return s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "downloaded", output, "")
		}
	}
	adSignatures, err := s.confirmedAdImageSignatures(ctx)
	if err != nil {
		return fmt.Errorf("load confirmed ad image signatures: %w", err)
	}
	archiveResult, err := writeCBZWithAdFilterBeforeInstall(ctx, client, output, pages, adSignatures, func(archiveHash string, removed []model.AdImageRemovedPage) error {
		return s.appendRemovedAdPageRecords(ctx, output, archiveHash, removed)
	}, func(done, total int) {
		progress.PagesDone = done
		progress.PagesTotal = total
		s.setDownloadProgress(progress)
	})
	if err != nil {
		return err
	}
	item := model.ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: chapter.Title, Path: output, PageCount: archiveResult.PageCount}
	if err := s.store.RecordDownloadedChapter(ctx, item); err != nil {
		return fmt.Errorf("record downloaded chapter: %w", err)
	}
	s.notifyDownloadedChapter(item)
	s.notifyAdFilteredChapter(item, len(archiveResult.RemovedAds))
	if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "downloaded", output, ""); err != nil {
		return fmt.Errorf("save chapter state: %w", err)
	}
	return nil
}

// CanonicalTitleSourceDirectory returns the title-first archive directory.
// Connector and source-ID folders keep alternate editions from overwriting
// one another, while the top-level directory remains the canonical title.
func CanonicalTitleSourceDirectory(downloadRoot, titleDirectory, connector, mangaID, language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	if language == "" {
		language = "unknown"
	}
	return filepath.Join(CanonicalTitleSourceRoot(downloadRoot, titleDirectory, connector, mangaID), safeComponent(language))
}

func CanonicalTitleSourceRoot(downloadRoot, titleDirectory, connector, mangaID string) string {
	return filepath.Join(downloadRoot, safeComponent(titleDirectory), safeComponent(connector), model.CanonicalSourceDirectoryName(connector, mangaID))
}

const (
	maxArchivedPageBytes      = 80 << 20
	maxAdSignatureBufferBytes = 16 << 20
)

type cbzWriteResult struct {
	PageCount  int
	RemovedAds []model.AdImageRemovedPage
}

type allConfirmedAdPagesError struct {
	pageCount int
}

func (e *allConfirmedAdPagesError) Error() string {
	return fmt.Sprintf("all %d chapter pages matched confirmed advertisement images", e.pageCount)
}

func isAllConfirmedAdPagesError(err error) bool {
	var allAdsErr *allConfirmedAdPagesError
	return errors.As(err, &allAdsErr)
}

func writeCBZ(ctx context.Context, client *http.Client, destination string, pages []Page, onPage ...func(done, total int)) error {
	_, err := writeCBZWithAdFilter(ctx, client, destination, pages, nil, onPage...)
	return err
}

func writeCBZWithAdFilter(ctx context.Context, client *http.Client, destination string, pages []Page, adSignatures []model.AdImageSignature, onPage ...func(done, total int)) (result cbzWriteResult, err error) {
	return writeCBZWithAdFilterBeforeInstall(ctx, client, destination, pages, adSignatures, nil, onPage...)
}

func writeCBZWithAdFilterBeforeInstall(ctx context.Context, client *http.Client, destination string, pages []Page, adSignatures []model.AdImageSignature, beforeInstall func(archiveSHA256 string, removed []model.AdImageRemovedPage) error, onPage ...func(done, total int)) (result cbzWriteResult, err error) {
	directory := filepath.Dir(destination)
	file, err := os.CreateTemp(directory, ".hakuneko-*.tmp")
	if err != nil {
		return result, fmt.Errorf("create temporary archive: %w", err)
	}
	temporary := file.Name()
	defer func() {
		_ = file.Close()
		if err != nil {
			_ = os.Remove(temporary)
		}
	}()
	archive := zip.NewWriter(file)
	for index, page := range pages {
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, page.URL, nil)
		if requestErr != nil {
			return result, requestErr
		}
		request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
		if page.Referer != "" {
			request.Header.Set("Referer", page.Referer)
		}
		if client == nil {
			client = &http.Client{Timeout: 90 * time.Second}
		}
		response, requestErr := client.Do(request)
		if requestErr != nil {
			return result, fmt.Errorf("download page %d: %w", index+1, requestErr)
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			_ = response.Body.Close()
			return result, fmt.Errorf("download page %d returned HTTP %d", index+1, response.StatusCode)
		}
		mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if strings.HasPrefix(mediaType, "text/") || mediaType == "application/xhtml+xml" || mediaType == "application/json" {
			_ = response.Body.Close()
			return result, fmt.Errorf("download page %d returned %s instead of an image", index+1, mediaType)
		}
		body := bufio.NewReader(response.Body)
		prefix, _ := body.Peek(512)
		if looksLikeHTMLDocument(prefix) {
			_ = response.Body.Close()
			return result, fmt.Errorf("download page %d returned HTML instead of an image", index+1)
		}
		entryName := mangaFireImageName(index, page, response.Header.Get("Content-Type"))
		candidateBytes, completeCandidate, readErr := pageBytesForAdSignature(body, response.ContentLength, page.Scramble > 0, adSignatures)
		if readErr != nil {
			_ = response.Body.Close()
			return result, fmt.Errorf("read page %d for ad signature check: %w", index+1, readErr)
		}
		if completeCandidate {
			if signature, matched := confirmedAdImageMatch(candidateBytes, adSignatures); matched {
				_ = response.Body.Close()
				result.RemovedAds = append(result.RemovedAds, model.AdImageRemovedPage{
					EntryName: entryName, EntryIndex: index,
					EntryCRC32: crc32.ChecksumIEEE(candidateBytes), ImageSHA256: signature.SHA256,
					CopyPath: signature.CopyPath, RemovedAt: time.Now().UTC(),
				})
				if len(onPage) > 0 && onPage[0] != nil {
					onPage[0](index+1, len(pages))
				}
				continue
			}
		}
		header := &zip.FileHeader{Name: entryName, Method: zip.Store}
		entry, createErr := archive.CreateHeader(header)
		if createErr != nil {
			_ = response.Body.Close()
			return result, createErr
		}
		var written int
		var copyErr error
		if len(candidateBytes) > 0 {
			written, copyErr = writeBufferedImagePage(entry, candidateBytes, body, completeCandidate)
		} else if page.Scramble > 0 {
			written, copyErr = writeMangaFireImage(entry, body, page.Scramble)
		} else {
			var count int64
			count, copyErr = io.Copy(entry, io.LimitReader(body, maxArchivedPageBytes+1))
			written = int(count)
		}
		_ = response.Body.Close()
		if copyErr != nil {
			return result, fmt.Errorf("write page %d: %w", index+1, copyErr)
		}
		if written == 0 {
			return result, fmt.Errorf("download page %d returned an empty image", index+1)
		}
		if written > maxArchivedPageBytes {
			return result, fmt.Errorf("page %d exceeded 80 MiB", index+1)
		}
		result.PageCount++
		if len(onPage) > 0 && onPage[0] != nil {
			onPage[0](index+1, len(pages))
		}
	}
	if len(pages) > 0 && result.PageCount == 0 {
		return result, &allConfirmedAdPagesError{pageCount: len(pages)}
	}
	if err = archive.Close(); err != nil {
		return result, fmt.Errorf("finish chapter archive: %w", err)
	}
	if err = file.Sync(); err != nil {
		return result, fmt.Errorf("sync chapter archive: %w", err)
	}
	if err = file.Close(); err != nil {
		return result, fmt.Errorf("close chapter archive: %w", err)
	}
	if len(result.RemovedAds) > 0 && beforeInstall != nil {
		archiveHash, hashErr := sha256File(temporary)
		if hashErr != nil {
			return result, fmt.Errorf("hash chapter archive before install: %w", hashErr)
		}
		if manifestErr := beforeInstall(archiveHash, result.RemovedAds); manifestErr != nil {
			return result, fmt.Errorf("record removed ad pages before installing chapter: %w", manifestErr)
		}
	}
	if err = os.Rename(temporary, destination); err != nil {
		return result, fmt.Errorf("install chapter archive: %w", err)
	}
	return result, nil
}

func pageBytesForAdSignature(body *bufio.Reader, contentLength int64, scrambled bool, signatures []model.AdImageSignature) ([]byte, bool, error) {
	if scrambled || len(signatures) == 0 {
		return nil, false, nil
	}
	shouldCheck := contentLength < 0
	if contentLength >= 0 && contentLength <= maxAdSignatureBufferBytes {
		for _, signature := range signatures {
			if signature.Classification == "confirmed-ad" && signature.ByteSize == contentLength {
				shouldCheck = true
				break
			}
		}
	}
	if !shouldCheck {
		return nil, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(body, maxAdSignatureBufferBytes+1))
	if err != nil {
		return nil, false, err
	}
	return data, len(data) <= maxAdSignatureBufferBytes, nil
}

func confirmedAdImageMatch(data []byte, signatures []model.AdImageSignature) (model.AdImageSignature, bool) {
	if len(data) == 0 {
		return model.AdImageSignature{}, false
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	for _, signature := range signatures {
		if signature.Classification == "confirmed-ad" && signature.ByteSize == int64(len(data)) && signature.SHA256 == hash {
			return signature, true
		}
	}
	return model.AdImageSignature{}, false
}

func writeBufferedImagePage(destination io.Writer, data []byte, remainder io.Reader, complete bool) (int, error) {
	written, err := destination.Write(data)
	if err != nil {
		return written, err
	}
	if written != len(data) {
		return written, io.ErrShortWrite
	}
	if complete {
		return written, nil
	}
	remainingLimit := maxArchivedPageBytes - int64(written) + 1
	if remainingLimit <= 0 {
		return written, fmt.Errorf("page exceeded %d MiB", maxArchivedPageBytes>>20)
	}
	count, err := io.Copy(destination, io.LimitReader(remainder, remainingLimit))
	written += int(count)
	if err != nil {
		return written, err
	}
	return written, nil
}

func looksLikeHTMLDocument(data []byte) bool {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	lower := bytes.ToLower(data)
	for _, prefix := range [][]byte{[]byte("<!doctype html"), []byte("<html"), []byte("<head"), []byte("<body")} {
		if bytes.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func pageExtension(address, contentType string) string {
	if parsed, err := url.Parse(address); err == nil {
		ext := strings.ToLower(filepath.Ext(parsed.Path))
		if ext == ".jpeg" {
			return ".jpg"
		}
		if ext == ".jpg" || ext == ".png" || ext == ".webp" || ext == ".gif" || ext == ".avif" {
			return ext
		}
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType == "image/jpeg" {
		return ".jpg"
	}
	if extensions, _ := mime.ExtensionsByType(mediaType); len(extensions) > 0 {
		return extensions[0]
	}
	return ".jpg"
}

func safeComponent(value string) string {
	var output strings.Builder
	for _, char := range strings.TrimSpace(value) {
		if unicode.IsControl(char) || char == '/' || char == '\\' {
			continue
		}
		output.WriteRune(char)
	}
	return strings.TrimRight(strings.TrimSpace(output.String()), ". ")
}

const maxChapterArchiveFilenameBytes = 240

func chapterArchiveFilename(chapterTitle, chapterFormat string) (string, error) {
	name := safeComponent(chapterTitle)
	if name == "" {
		name = "Chapter"
	}
	if len(chapterFormat) >= maxChapterArchiveFilenameBytes {
		return "", fmt.Errorf("archive extension is %d bytes; filename budget is %d", len(chapterFormat), maxChapterArchiveFilenameBytes)
	}
	nameBudget := maxChapterArchiveFilenameBytes - len(chapterFormat)
	if len(name) > nameBudget {
		checksum := sha256.Sum256([]byte(name))
		suffix := " [" + hex.EncodeToString(checksum[:8]) + "]"
		prefixBudget := nameBudget - len(suffix)
		if prefixBudget <= 0 {
			return "", fmt.Errorf("archive extension leaves no room for a chapter title")
		}
		prefix := strings.TrimRight(truncateUTF8Bytes(name, prefixBudget), ". ")
		if prefix == "" {
			prefix = "C"
		}
		name = prefix + suffix
	}
	return name + chapterFormat, nil
}

// ChapterArchiveFilename returns the bounded, filesystem-safe archive name
// used for downloaded chapters. Archive import and migration tools use the
// same naming rules to avoid collisions with future downloads.
func ChapterArchiveFilename(chapterTitle, chapterFormat string) (string, error) {
	return chapterArchiveFilename(chapterTitle, chapterFormat)
}

func truncateUTF8Bytes(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	end := maxBytes
	for end > 0 && !utf8.ValidString(value[:end]) {
		end--
	}
	return value[:end]
}

func pathExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func normalizeLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "en", "english":
		return "en"
	case "id", "indonesian", "bahasa indonesia":
		return "id"
	default:
		return ""
	}
}

func shortError(err error) string {
	if err == nil {
		return ""
	}
	value := strings.TrimSpace(err.Error())
	if len(value) > 500 {
		value = value[:500]
	}
	return value
}

func (s *Scanner) persist(ctx context.Context, status model.ScanStatus) error {
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.store.SaveScanStatus(writeCtx, status)
}

func (s *Scanner) setTerminalError(err error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	status, readErr := s.store.ScanStatus(ctx)
	if readErr != nil {
		return readErr
	}
	status.State = "failed"
	status.LastError = shortError(err)
	return s.persist(ctx, status)
}
