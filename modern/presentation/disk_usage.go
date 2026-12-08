package presentation

import (
	"context"
	"errors"
	"fmt"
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
	mu         sync.Mutex
	loadedAt   time.Time
	retryAt    time.Time
	report     diskUsageReport
	byTitle    map[string]model.DownloadedUsage
	byChapter  map[string]map[string]struct{}
	loaded     bool
	refreshing bool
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

func (s *Server) downloadUsage(_ context.Context) (diskUsageReport, map[string]model.DownloadedUsage, error) {
	s.diskUsage.mu.Lock()
	now := time.Now()
	stale := !s.diskUsage.loaded || now.Sub(s.diskUsage.loadedAt) >= 60*time.Second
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
		go s.refreshDownloadUsage()
	}
	return report, byTitle, nil
}

func (s *Server) refreshDownloadUsage() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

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
	byTitle := make(map[string]model.DownloadedUsage)
	byChapter := make(map[string]map[string]struct{})
	seenPaths := make(map[string]struct{}, len(files))
	seenTitlePaths := make(map[string]map[string]struct{})
	physicalBytesByConnector := make(map[string]int64)
	for index, file := range files {
		if index%128 == 0 {
			if err := ctx.Err(); err != nil {
				s.failDownloadUsageRefresh(err)
				return
			}
		}
		info, err := os.Stat(file.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			continue
		}
		bytes := info.Size()
		key := downloadUsageKey(file.Connector, file.MangaID)
		usage := byTitle[key]
		if seenTitlePaths[key] == nil {
			seenTitlePaths[key] = make(map[string]struct{})
		}
		if _, found := seenTitlePaths[key][file.Path]; !found {
			usage.Bytes += bytes
			seenTitlePaths[key][file.Path] = struct{}{}
		}
		usage.Chapters++
		if file.PageCount > 0 {
			usage.Pages += file.PageCount
			usage.PageCountedChapters++
		}
		byTitle[key] = usage
		if _, found := seenPaths[file.Path]; !found {
			report.DownloadedBytes += bytes
			physicalBytesByConnector[file.Connector] += bytes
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
	report.UpdatedAt = time.Now().UTC()
	s.diskUsage.mu.Lock()
	s.diskUsage.loadedAt = report.UpdatedAt
	report.Refreshing = false
	report.RefreshError = ""
	s.diskUsage.report = report
	s.diskUsage.byTitle = byTitle
	s.diskUsage.byChapter = byChapter
	s.diskUsage.loaded = true
	s.diskUsage.refreshing = false
	s.diskUsage.retryAt = time.Time{}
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
