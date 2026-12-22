package presentation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
)

type diskUsageCache struct {
	mu             sync.Mutex
	loadedAt       time.Time
	retryAt        time.Time
	revision       uint64
	dataVersion    int64
	hasDataVersion bool
	report         diskUsageReport
	byTitle        map[string]model.DownloadedUsage
	byChapter      map[string]map[string]struct{}
	chapterFiles   map[downloadedChapterKey]model.DownloadedChapterFile
	pendingFiles   map[downloadedChapterKey]model.DownloadedChapterFile
	loaded         bool
	refreshing     bool
}

type downloadedChapterKey struct {
	connector string
	mangaID   string
	titleKey  string
}

type diskUsageReport struct {
	DownloadedBytes      int64                   `json:"downloadedBytes"`
	DownloadedReady      bool                    `json:"downloadedReady"`
	FilesystemFreeBytes  int64                   `json:"filesystemFreeBytes"`
	FilesystemTotalBytes int64                   `json:"filesystemTotalBytes"`
	FilesystemUsedBytes  int64                   `json:"filesystemUsedBytes"`
	FilesystemReady      bool                    `json:"filesystemReady"`
	FilesystemPath       string                  `json:"filesystemPath,omitempty"`
	ByConnector          []connectorStorageUsage `json:"byConnector"`
	UpdatedAt            time.Time               `json:"updatedAt"`
	Refreshing           bool                    `json:"refreshing"`
	RefreshError         string                  `json:"refreshError,omitempty"`
	Error                string                  `json:"error,omitempty"`
	Warning              string                  `json:"warning,omitempty"`
}

type connectorStorageUsage struct {
	Connector string `json:"connector"`
	Titles    int    `json:"titles"`
	Chapters  int    `json:"chapters"`
	Bytes     int64  `json:"bytes"`
}

func downloadUsageKey(connector, mangaID string) string {
	return connector + "\x00" + mangaID
}

func (s *Server) downloadUsage(ctx context.Context) (diskUsageReport, map[string]model.DownloadedUsage, error) {
	var dataVersion int64
	if s.store != nil {
		var err error
		dataVersion, err = s.store.DataVersion(ctx)
		if err != nil {
			return diskUsageReport{}, nil, fmt.Errorf("read downloaded-data version: %w", err)
		}
	}
	s.diskUsage.mu.Lock()
	now := time.Now()
	initial := !s.diskUsage.loaded
	externallyChanged := s.store != nil && s.diskUsage.loaded && s.diskUsage.hasDataVersion && dataVersion != s.diskUsage.dataVersion
	stale := initial || externallyChanged || now.Sub(s.diskUsage.loadedAt) >= 24*time.Hour
	startRefresh := stale && !s.diskUsage.refreshing && !now.Before(s.diskUsage.retryAt)
	if startRefresh {
		s.diskUsage.refreshing = true
	}
	report := s.diskUsage.report
	report.Refreshing = s.diskUsage.refreshing
	if report.UpdatedAt.IsZero() {
		report.UpdatedAt = now.UTC()
	}
	if report.Refreshing && report.Warning == "" {
		report.Warning = "Downloaded file sizes are being calculated."
	}
	byTitle := s.diskUsage.byTitle
	s.diskUsage.mu.Unlock()
	if startRefresh {
		if initial {
			loaded, err := s.loadCachedDownloadUsage(ctx)
			if err != nil {
				s.failDownloadUsageRefresh(err)
			} else if !loaded {
				go s.refreshDownloadUsage()
			} else if s.store != nil {
				s.diskUsage.mu.Lock()
				s.diskUsage.dataVersion = dataVersion
				s.diskUsage.hasDataVersion = true
				s.diskUsage.mu.Unlock()
			}
		} else {
			go s.refreshDownloadUsage()
		}
	}
	s.diskUsage.mu.Lock()
	report = s.diskUsage.report
	report.Refreshing = s.diskUsage.refreshing
	byTitle = s.diskUsage.byTitle
	s.diskUsage.mu.Unlock()
	return report, byTitle, nil
}

func (s *Server) loadCachedDownloadUsage(ctx context.Context) (bool, error) {
	s.diskUsage.mu.Lock()
	revision := s.diskUsage.revision
	s.diskUsage.mu.Unlock()

	files, err := s.store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		return false, err
	}
	chapterFiles := make(map[downloadedChapterKey]model.DownloadedChapterFile, len(files))
	for _, file := range files {
		if file.Path != "" && file.FileSizeBytes <= 0 {
			return false, nil
		}
		chapterFiles[downloadedChapterKey{file.Connector, file.MangaID, file.TitleKey}] = file
	}

	report := diskUsageReport{UpdatedAt: time.Now().UTC(), ByConnector: []connectorStorageUsage{}}
	filesystem, measuredPath, fallback, filesystemErr := statFilesystemForPath(s.downloadDir)
	if filesystemErr != nil {
		report.Error = filesystemErr.Error()
	} else {
		report.FilesystemReady = true
		report.FilesystemPath = measuredPath
		blockSize := int64(filesystem.Bsize)
		report.FilesystemTotalBytes = int64(filesystem.Blocks) * blockSize
		report.FilesystemFreeBytes = int64(filesystem.Bavail) * blockSize
		report.FilesystemUsedBytes = int64(filesystem.Blocks-filesystem.Bfree) * blockSize
		if fallback {
			report.Warning = fmt.Sprintf("Download directory %q is missing; free space is for the nearest existing parent %q.", s.downloadDir, measuredPath)
		}
	}
	report, byTitle, byChapter := aggregateDownloadedUsage(chapterFiles, report)

	s.diskUsage.mu.Lock()
	defer s.diskUsage.mu.Unlock()
	if revision != s.diskUsage.revision {
		return false, nil
	}
	mergePendingDownloadedChapterFiles(chapterFiles, s.diskUsage.pendingFiles)
	s.diskUsage.pendingFiles = nil
	report, byTitle, byChapter = aggregateDownloadedUsage(chapterFiles, report)
	now := report.UpdatedAt
	report.Refreshing = false
	report.DownloadedReady = true
	s.diskUsage.loadedAt = now
	s.diskUsage.report = report
	s.diskUsage.byTitle = byTitle
	s.diskUsage.byChapter = byChapter
	s.diskUsage.chapterFiles = chapterFiles
	s.diskUsage.loaded = true
	s.diskUsage.refreshing = false
	s.diskUsage.retryAt = time.Time{}
	return true, nil
}

func (s *Server) refreshDownloadUsage() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var dataVersion int64
	if s.store != nil {
		var err error
		dataVersion, err = s.store.DataVersion(ctx)
		if err != nil {
			s.failDownloadUsageRefresh(err)
			return
		}
	}
	s.diskUsage.mu.Lock()
	revision := s.diskUsage.revision
	s.diskUsage.mu.Unlock()

	report := diskUsageReport{UpdatedAt: time.Now().UTC(), ByConnector: []connectorStorageUsage{}}
	filesystem, measuredPath, fallback, filesystemErr := statFilesystemForPath(s.downloadDir)
	if filesystemErr != nil {
		report.Error = filesystemErr.Error()
	} else {
		report.FilesystemReady = true
		report.FilesystemPath = measuredPath
		blockSize := int64(filesystem.Bsize)
		report.FilesystemTotalBytes = int64(filesystem.Blocks) * blockSize
		report.FilesystemFreeBytes = int64(filesystem.Bavail) * blockSize
		report.FilesystemUsedBytes = int64(filesystem.Blocks-filesystem.Bfree) * blockSize
		if fallback {
			report.Warning = fmt.Sprintf("Download directory %q is missing; free space is for the nearest existing parent %q.", s.downloadDir, measuredPath)
		}
	}

	s.diskUsage.mu.Lock()
	cached := s.diskUsage.report
	cached.FilesystemReady = report.FilesystemReady
	cached.FilesystemPath = report.FilesystemPath
	cached.FilesystemFreeBytes = report.FilesystemFreeBytes
	cached.FilesystemTotalBytes = report.FilesystemTotalBytes
	cached.FilesystemUsedBytes = report.FilesystemUsedBytes
	cached.Error = report.Error
	if report.Warning != "" {
		cached.Warning = report.Warning
	}
	cached.Refreshing = true
	s.diskUsage.report = cached
	s.diskUsage.mu.Unlock()

	files, err := s.store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		s.failDownloadUsageRefresh(err)
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Path != files[j].Path {
			return files[i].Path < files[j].Path
		}
		if files[i].Connector != files[j].Connector {
			return files[i].Connector < files[j].Connector
		}
		if files[i].MangaID != files[j].MangaID {
			return files[i].MangaID < files[j].MangaID
		}
		return files[i].TitleKey < files[j].TitleKey
	})
	chapterFiles := make(map[downloadedChapterKey]model.DownloadedChapterFile, len(files))
	updates := make([]model.DownloadedChapterFileSize, 0)
	for index, file := range files {
		if index%128 == 0 {
			if err := ctx.Err(); err != nil {
				s.failDownloadUsageRefresh(err)
				return
			}
		}
		key := downloadedChapterKey{file.Connector, file.MangaID, file.TitleKey}
		if file.FileSizeBytes > 0 {
			// Completed downloads persist their size in SQLite. Re-stat only
			// uncached rows; walking every archive on the mounted download
			// volume can otherwise make this refresh time out and repeat.
			chapterFiles[key] = file
			continue
		}
		info, err := os.Stat(file.Path)
		if errors.Is(err, os.ErrNotExist) {
			if file.FileSizeBytes != 0 {
				updates = append(updates, model.DownloadedChapterFileSize{Connector: file.Connector, MangaID: file.MangaID, TitleKey: file.TitleKey})
			}
			if len(updates) >= 128 {
				if err := s.store.UpdateDownloadedChapterFileSizes(ctx, updates); err != nil {
					s.failDownloadUsageRefresh(err)
					return
				}
				updates = updates[:0]
			}
			continue
		}
		if err != nil {
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		previousSize := file.FileSizeBytes
		file.FileSizeBytes = info.Size()
		chapterFiles[key] = file
		if previousSize != file.FileSizeBytes {
			updates = append(updates, model.DownloadedChapterFileSize{Connector: file.Connector, MangaID: file.MangaID, TitleKey: file.TitleKey, Bytes: file.FileSizeBytes})
			if len(updates) >= 128 {
				if err := s.store.UpdateDownloadedChapterFileSizes(ctx, updates); err != nil {
					s.failDownloadUsageRefresh(err)
					return
				}
				updates = updates[:0]
			}
		}
	}
	if err := s.store.UpdateDownloadedChapterFileSizes(ctx, updates); err != nil {
		s.failDownloadUsageRefresh(err)
		return
	}
	report, byTitle, byChapter := aggregateDownloadedUsage(chapterFiles, report)
	report.UpdatedAt = time.Now().UTC()
	s.diskUsage.mu.Lock()
	if revision != s.diskUsage.revision {
		s.diskUsage.mu.Unlock()
		go s.refreshDownloadUsage()
		return
	}
	mergePendingDownloadedChapterFiles(chapterFiles, s.diskUsage.pendingFiles)
	s.diskUsage.pendingFiles = nil
	report, byTitle, byChapter = aggregateDownloadedUsage(chapterFiles, report)
	s.diskUsage.loadedAt = report.UpdatedAt
	report.Refreshing = false
	report.RefreshError = ""
	s.diskUsage.report = report
	s.diskUsage.byTitle = byTitle
	s.diskUsage.byChapter = byChapter
	s.diskUsage.chapterFiles = chapterFiles
	s.diskUsage.loaded = true
	s.diskUsage.refreshing = false
	s.diskUsage.retryAt = time.Time{}
	if s.store != nil {
		s.diskUsage.dataVersion = dataVersion
		s.diskUsage.hasDataVersion = true
	}
	s.diskUsage.mu.Unlock()
}

func aggregateDownloadedUsage(chapterFiles map[downloadedChapterKey]model.DownloadedChapterFile, report diskUsageReport) (diskUsageReport, map[string]model.DownloadedUsage, map[string]map[string]struct{}) {
	files := make([]model.DownloadedChapterFile, 0, len(chapterFiles))
	for _, file := range chapterFiles {
		files = append(files, file)
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Path != files[j].Path {
			return files[i].Path < files[j].Path
		}
		if files[i].Connector != files[j].Connector {
			return files[i].Connector < files[j].Connector
		}
		if files[i].MangaID != files[j].MangaID {
			return files[i].MangaID < files[j].MangaID
		}
		return files[i].TitleKey < files[j].TitleKey
	})
	report.DownloadedBytes = 0
	byTitle := make(map[string]model.DownloadedUsage)
	byChapter := make(map[string]map[string]struct{})
	seenPaths := make(map[string]struct{}, len(files))
	seenTitlePaths := make(map[string]map[string]struct{})
	physicalBytesByConnector := make(map[string]int64)
	for _, file := range files {
		key := downloadUsageKey(file.Connector, file.MangaID)
		usage := byTitle[key]
		if seenTitlePaths[key] == nil {
			seenTitlePaths[key] = make(map[string]struct{})
		}
		if _, found := seenTitlePaths[key][file.Path]; !found {
			usage.Bytes += file.FileSizeBytes
			seenTitlePaths[key][file.Path] = struct{}{}
		}
		usage.Chapters++
		if file.PageCount > 0 {
			usage.Pages += file.PageCount
			usage.PageCountedChapters++
		}
		byTitle[key] = usage
		if _, found := seenPaths[file.Path]; !found {
			report.DownloadedBytes += file.FileSizeBytes
			physicalBytesByConnector[file.Connector] += file.FileSizeBytes
			seenPaths[file.Path] = struct{}{}
		}
		if file.TitleKey != "" {
			if byChapter[key] == nil {
				byChapter[key] = make(map[string]struct{})
			}
			byChapter[key][file.TitleKey] = struct{}{}
		}
	}
	report.ByConnector = summarizeConnectorStorage(byTitle, physicalBytesByConnector)
	report.DownloadedReady = true
	return report, byTitle, byChapter
}

func mergePendingDownloadedChapterFiles(chapterFiles, pending map[downloadedChapterKey]model.DownloadedChapterFile) {
	for key, file := range pending {
		chapterFiles[key] = file
	}
}

func (s *Server) updateDownloadedChapterUsage(item model.ExistingChapter) {
	info, err := os.Stat(item.Path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	file := model.DownloadedChapterFile{
		Connector:     item.Connector,
		MangaID:       item.MangaID,
		TitleKey:      item.TitleKey,
		Title:         item.Title,
		Path:          item.Path,
		PageCount:     item.PageCount,
		FileSizeBytes: info.Size(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = s.store.UpdateDownloadedChapterFileSizes(ctx, []model.DownloadedChapterFileSize{{
		Connector: file.Connector,
		MangaID:   file.MangaID,
		TitleKey:  file.TitleKey,
		Bytes:     file.FileSizeBytes,
	}})
	cancel()
	if err != nil {
		logger := s.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("persist completed chapter file size", "connector", item.Connector, "error", err)
	}
	key := downloadedChapterKey{file.Connector, file.MangaID, file.TitleKey}
	s.diskUsage.mu.Lock()
	if s.diskUsage.refreshing {
		if s.diskUsage.pendingFiles == nil {
			s.diskUsage.pendingFiles = make(map[downloadedChapterKey]model.DownloadedChapterFile)
		}
		s.diskUsage.pendingFiles[key] = file
	}
	if !s.diskUsage.loaded {
		if s.diskUsage.pendingFiles == nil {
			s.diskUsage.pendingFiles = make(map[downloadedChapterKey]model.DownloadedChapterFile)
		}
		s.diskUsage.pendingFiles[key] = file
		s.diskUsage.mu.Unlock()
		return
	}
	if s.diskUsage.chapterFiles == nil {
		s.diskUsage.chapterFiles = make(map[downloadedChapterKey]model.DownloadedChapterFile)
	}
	s.diskUsage.chapterFiles[key] = file
	report, byTitle, byChapter := aggregateDownloadedUsage(s.diskUsage.chapterFiles, s.diskUsage.report)
	report.UpdatedAt = time.Now().UTC()
	report.Refreshing = s.diskUsage.refreshing
	s.diskUsage.loadedAt = report.UpdatedAt
	s.diskUsage.report = report
	s.diskUsage.byTitle = byTitle
	s.diskUsage.byChapter = byChapter
	s.diskUsage.mu.Unlock()
}

func (s *Server) invalidateDownloadUsage() {
	s.diskUsage.mu.Lock()
	s.diskUsage.revision++
	s.diskUsage.loadedAt = time.Time{}
	s.diskUsage.pendingFiles = nil
	s.diskUsage.mu.Unlock()
}

func (s *Server) failDownloadUsageRefresh(refreshErr error) {
	now := time.Now().UTC()
	s.diskUsage.mu.Lock()
	s.diskUsage.refreshing = false
	s.diskUsage.retryAt = now.Add(15 * time.Second)
	s.diskUsage.report.RefreshError = refreshErr.Error()
	s.diskUsage.report.Refreshing = false
	s.diskUsage.report.UpdatedAt = now
	s.diskUsage.mu.Unlock()
}

func summarizeConnectorStorage(byTitle map[string]model.DownloadedUsage, physicalBytesByConnector map[string]int64) []connectorStorageUsage {
	byConnector := make(map[string]connectorStorageUsage)
	for key, usage := range byTitle {
		connector, _, ok := strings.Cut(key, "\x00")
		if !ok || connector == "" {
			continue
		}
		total := byConnector[connector]
		total.Connector = connector
		total.Titles++
		total.Chapters += usage.Chapters
		byConnector[connector] = total
	}

	result := make([]connectorStorageUsage, 0, len(byConnector))
	for connector, usage := range byConnector {
		usage.Bytes = physicalBytesByConnector[connector]
		result = append(result, usage)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Bytes == result[j].Bytes {
			return result[i].Connector < result[j].Connector
		}
		return result[i].Bytes > result[j].Bytes
	})
	return result
}

func statFilesystemForPath(path string) (syscall.Statfs_t, string, bool, error) {
	if path == "" {
		return syscall.Statfs_t{}, "", false, errors.New("download directory is empty")
	}
	requested := filepath.Clean(path)
	candidate := requested
	for {
		var filesystem syscall.Statfs_t
		err := syscall.Statfs(candidate, &filesystem)
		if err == nil {
			return filesystem, candidate, candidate != requested, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return syscall.Statfs_t{}, "", false, fmt.Errorf("stat filesystem for download directory %q: %w", requested, err)
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return syscall.Statfs_t{}, "", false, fmt.Errorf("stat filesystem for download directory %q: %w", requested, err)
		}
		candidate = parent
	}
}
