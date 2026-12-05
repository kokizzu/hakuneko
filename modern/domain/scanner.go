package domain

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/kokizzu/hakuneko-modern/model"
)

type Scanner struct {
	store               *model.Store
	connectors          map[string]Connector
	client              *http.Client
	downloadDir         string
	useSubdirectory     bool
	chapterFormat       string
	connectorRetryDelay time.Duration
	mu                  sync.Mutex
	downloadMu          sync.Mutex
	running             bool
}

type connectorScanSummary struct {
	attempted int
	failed    int
	lastError string
}

var connectorHTTPStatus = regexp.MustCompile(`\b([1-5][0-9]{2})\b`)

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
		client:              &http.Client{Timeout: 90 * time.Second},
		downloadDir:         downloadDir,
		useSubdirectory:     useSubdirectory,
		chapterFormat:       chapterFormat,
		connectorRetryDelay: 14 * 24 * time.Hour,
	}
}

func (s *Scanner) SetConnectorRetryDelay(delay time.Duration) {
	if delay < 0 {
		delay = 14 * 24 * time.Hour
	}
	s.connectorRetryDelay = delay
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
	chapters, err := connector.ListChapters(ctx, s.client, bookmark)
	if err != nil {
		return nil, err
	}
	for index := range chapters {
		chapters[index].Language = scannerChapterLanguage(bookmark, chapters[index])
	}
	return chapters, nil
}

func (s *Scanner) DownloadMangaChapter(ctx context.Context, bookmark model.Bookmark, chapterID string) (model.DownloadedChapter, error) {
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
	go func() {
		defer func() {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}()
		if runErr := s.Run(context.Background()); runErr != nil {
			_ = s.setTerminalError(runErr)
		}
	}()
	return true, nil
}

func (s *Scanner) Run(ctx context.Context) error {
	if s.downloadDir == "" {
		return errors.New("download directory is not configured")
	}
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
	if s.connectorRetryDelay > 0 {
		cooldowns, err = s.store.ActiveConnectorCooldowns(ctx, time.Now().UTC())
		if err != nil {
			return fmt.Errorf("read connector retry cooldowns: %w", err)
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
			if connector != nil {
				if until, coolingDown := cooldowns[bookmark.Connector]; coolingDown && time.Now().Before(until) {
					status.Deferred++
				} else {
					result := connectorResults[bookmark.Connector]
					if result == nil {
						result = &connectorScanSummary{}
						connectorResults[bookmark.Connector] = result
					}
					result.attempted++
					connectorOK, scanErr := s.scanBookmark(ctx, connector, bookmark, &status)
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
	if s.connectorRetryDelay > 0 {
		for connector, result := range connectorResults {
			if result.attempted == 0 {
				continue
			}
			if result.failed == result.attempted {
				until := time.Now().UTC().Add(s.connectorRetryDelay)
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
	status.State = "complete"
	if status.Errors > 0 {
		status.State = "complete_with_errors"
	}
	return s.persist(ctx, status)
}

func (s *Scanner) scanBookmark(ctx context.Context, connector Connector, bookmark model.Bookmark, status *model.ScanStatus) (bool, error) {
	chapters, err := connector.ListChapters(ctx, s.client, bookmark)
	if err != nil {
		category := connectorErrorCategory(err)
		recordErr := s.store.RecordConnectorOutcome(ctx, bookmark.Connector, "error", category)
		wrapped := fmt.Errorf("%s / %s: list chapters: %w", bookmark.Connector, bookmark.Title, err)
		if recordErr != nil {
			wrapped = errors.Join(wrapped, fmt.Errorf("record connector error: %w", recordErr))
		}
		return false, wrapped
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
	baselined, err := s.store.HasBookmarkBaseline(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return true, fmt.Errorf("check chapter baseline: %w", err)
	}
	if !baselined {
		for _, chapter := range chapters {
			language := scannerChapterLanguage(bookmark, chapter)
			if language != "en" && language != "id" || chapter.ID == "" || strings.TrimSpace(chapter.Title) == "" {
				continue
			}
			chapter.Language = language
			titleKey := ChapterTitleKey(chapter.Title, language)
			if titleKey == "" {
				continue
			}
			state, path, found, err := s.store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, language)
			if err != nil {
				return true, fmt.Errorf("read chapter baseline: %w", err)
			}
			if found && state == "downloaded" && pathExists(path) {
				continue
			}
			exists, err := s.store.HasDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
			if err != nil {
				return true, fmt.Errorf("check local chapter baseline: %w", err)
			}
			if exists {
				continue
			}
			if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, language, "seen", "", ""); err != nil {
				return true, fmt.Errorf("save chapter baseline: %w", err)
			}
		}
		if err := s.store.MarkBookmarkBaseline(ctx, bookmark.Connector, bookmark.MangaID); err != nil {
			return true, fmt.Errorf("mark bookmark baseline: %w", err)
		}
		return true, nil
	}
	for _, chapter := range chapters {
		language := scannerChapterLanguage(bookmark, chapter)
		if language != "en" && language != "id" {
			continue
		}
		chapter.Language = language
		if chapter.ID == "" || strings.TrimSpace(chapter.Title) == "" {
			continue
		}
		titleKey := ChapterTitleKey(chapter.Title, language)
		if titleKey == "" {
			continue
		}
		state, path, found, err := s.store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, language)
		if err != nil {
			return true, fmt.Errorf("read chapter state: %w", err)
		}
		if found && state == "seen" || found && state == "downloaded" && pathExists(path) {
			continue
		}
		exists, err := s.store.HasDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
		if err != nil {
			return true, fmt.Errorf("check local chapter: %w", err)
		}
		if exists {
			continue
		}
		status.Queued++
		if err := s.persist(ctx, *status); err != nil {
			return true, err
		}
		if err := s.downloadChapter(ctx, connector, bookmark, chapter, titleKey); err != nil {
			_ = s.store.SaveChapter(context.Background(), bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, language, "error", "", shortError(err))
			_ = s.store.RecordConnectorOutcome(context.Background(), bookmark.Connector, "error", connectorErrorCategory(err))
			status.Errors++
			status.LastError = shortError(err)
			continue
		}
	}
	return true, nil
}

func connectorErrorCategory(err error) string {
	if err == nil {
		return "unknown error"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "unknown authority"):
		return "tls: certificate signed by unknown authority"
	case strings.Contains(message, "decode"):
		return "decode response error"
	case strings.Contains(message, "no such host"):
		return "no such host"
	case strings.Contains(message, "no chapters"):
		return "returned no chapters"
	case strings.Contains(message, "timeout"), strings.Contains(message, "timed out"):
		return "timeout"
	}
	if code := connectorHTTPStatus.FindString(message); code != "" {
		return code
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
	if rawLanguage == "" && bookmark.Connector != "mangadex" {
		language = "en"
	}
	return language
}

func (s *Scanner) downloadChapter(ctx context.Context, connector Connector, bookmark model.Bookmark, chapter Chapter, titleKey string) error {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	exists, err := s.store.HasDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "downloading", "", ""); err != nil {
		return err
	}
	pages, err := connector.ListPages(ctx, s.client, chapter)
	if err != nil {
		return fmt.Errorf("list pages for %s: %w", chapter.Title, err)
	}
	if len(pages) == 0 {
		return fmt.Errorf("no page images found for %s", chapter.Title)
	}
	if len(pages) > 1000 {
		return fmt.Errorf("refusing chapter with %d pages", len(pages))
	}
	directory := s.downloadDir
	if s.useSubdirectory {
		connectorName := bookmark.ConnectorName
		if connectorName == "" {
			connectorName = bookmark.Connector
		}
		directory = filepath.Join(directory, safeComponent(connectorName))
	}
	directory = filepath.Join(directory, safeComponent(bookmark.Title))
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create manga directory: %w", err)
	}
	chapterName := safeComponent(chapter.Title)
	if chapterName == "" {
		chapterName = "Chapter " + chapter.ID
	}
	fileName := chapterName + s.chapterFormat
	output := filepath.Join(directory, fileName)
	if pathExists(output) {
		if err := s.store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: chapter.Title, Path: output}); err != nil {
			return err
		}
		return s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "downloaded", output, "")
	}
	if err := writeCBZ(ctx, s.client, output, pages); err != nil {
		return err
	}
	if err := s.store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: chapter.Title, Path: output}); err != nil {
		return fmt.Errorf("record downloaded chapter: %w", err)
	}
	if err := s.store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "downloaded", output, ""); err != nil {
		return fmt.Errorf("save chapter state: %w", err)
	}
	return nil
}

func writeCBZ(ctx context.Context, client *http.Client, destination string, pages []Page) (err error) {
	directory := filepath.Dir(destination)
	file, err := os.CreateTemp(directory, ".hakuneko-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary archive: %w", err)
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
			return requestErr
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
			return fmt.Errorf("download page %d: %w", index+1, requestErr)
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			_ = response.Body.Close()
			return fmt.Errorf("download page %d returned HTTP %d", index+1, response.StatusCode)
		}
		entryName := mangaFireImageName(index, page, response.Header.Get("Content-Type"))
		header := &zip.FileHeader{Name: entryName, Method: zip.Store}
		entry, createErr := archive.CreateHeader(header)
		if createErr != nil {
			_ = response.Body.Close()
			return createErr
		}
		var written int
		var copyErr error
		if page.Scramble > 0 {
			written, copyErr = writeMangaFireImage(entry, response.Body, page.Scramble)
		} else {
			var count int64
			count, copyErr = io.Copy(entry, io.LimitReader(response.Body, 80<<20+1))
			written = int(count)
		}
		_ = response.Body.Close()
		if copyErr != nil {
			return fmt.Errorf("write page %d: %w", index+1, copyErr)
		}
		if written > 80<<20 {
			return fmt.Errorf("page %d exceeded 80 MiB", index+1)
		}
	}
	if err = archive.Close(); err != nil {
		return fmt.Errorf("finish chapter archive: %w", err)
	}
	if err = file.Sync(); err != nil {
		return fmt.Errorf("sync chapter archive: %w", err)
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("close chapter archive: %w", err)
	}
	if err = os.Rename(temporary, destination); err != nil {
		return fmt.Errorf("install chapter archive: %w", err)
	}
	return nil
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
