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
	mu       sync.Mutex
	loadedAt time.Time
	report   diskUsageReport
	byTitle  map[string]model.DownloadedUsage
	loaded   bool
}

type diskUsageReport struct {
	DownloadedBytes      int64                   `json:"downloadedBytes"`
	FilesystemFreeBytes  int64                   `json:"filesystemFreeBytes"`
	FilesystemTotalBytes int64                   `json:"filesystemTotalBytes"`
	FilesystemUsedBytes  int64                   `json:"filesystemUsedBytes"`
	FilesystemPath       string                  `json:"filesystemPath,omitempty"`
	ByConnector          []connectorStorageUsage `json:"byConnector"`
	UpdatedAt            time.Time               `json:"updatedAt"`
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
	s.diskUsage.mu.Lock()
	defer s.diskUsage.mu.Unlock()
	now := time.Now()
	if s.diskUsage.loaded && now.Sub(s.diskUsage.loadedAt) < 20*time.Second {
		return s.diskUsage.report, s.diskUsage.byTitle, nil
	}
	files, err := s.store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		return diskUsageReport{}, nil, err
	}
	report := diskUsageReport{UpdatedAt: now.UTC(), ByConnector: []connectorStorageUsage{}}
	byTitle := make(map[string]model.DownloadedUsage)
	seenPaths := make(map[string]struct{}, len(files))
	for _, file := range files {
		if _, found := seenPaths[file.Path]; found {
			continue
		}
		info, err := os.Stat(file.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			continue
		}
		seenPaths[file.Path] = struct{}{}
		bytes := info.Size()
		report.DownloadedBytes += bytes
		key := downloadUsageKey(file.Connector, file.MangaID)
		usage := byTitle[key]
		usage.Bytes += bytes
		usage.Chapters++
		byTitle[key] = usage
	}
	report.ByConnector = summarizeConnectorStorage(byTitle)
	filesystem, measuredPath, fallback, err := statFilesystemForPath(s.downloadDir)
	if err != nil {
		report.Error = err.Error()
	} else {
		report.FilesystemPath = measuredPath
		blockSize := int64(filesystem.Bsize)
		report.FilesystemTotalBytes = int64(filesystem.Blocks) * blockSize
		report.FilesystemFreeBytes = int64(filesystem.Bavail) * blockSize
		report.FilesystemUsedBytes = int64(filesystem.Blocks-filesystem.Bfree) * blockSize
		if fallback {
			report.Warning = fmt.Sprintf("Download directory %q is missing; free space is for the nearest existing parent %q.", s.downloadDir, measuredPath)
		}
	}
	s.diskUsage.loadedAt = now
	s.diskUsage.report = report
	s.diskUsage.byTitle = byTitle
	s.diskUsage.loaded = true
	return report, byTitle, nil
}

func summarizeConnectorStorage(byTitle map[string]model.DownloadedUsage) []connectorStorageUsage {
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
		total.Bytes += usage.Bytes
		byConnector[connector] = total
	}

	result := make([]connectorStorageUsage, 0, len(byConnector))
	for _, usage := range byConnector {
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
