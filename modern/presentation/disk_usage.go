package presentation

import (
	"context"
	"errors"
	"os"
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
	DownloadedBytes      int64     `json:"downloadedBytes"`
	FilesystemFreeBytes  int64     `json:"filesystemFreeBytes"`
	FilesystemTotalBytes int64     `json:"filesystemTotalBytes"`
	FilesystemUsedBytes  int64     `json:"filesystemUsedBytes"`
	UpdatedAt            time.Time `json:"updatedAt"`
	Error                string    `json:"error,omitempty"`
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
	report := diskUsageReport{UpdatedAt: now.UTC()}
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
	var filesystem syscall.Statfs_t
	if err := syscall.Statfs(s.downloadDir, &filesystem); err != nil {
		report.Error = err.Error()
	} else {
		blockSize := int64(filesystem.Bsize)
		report.FilesystemTotalBytes = int64(filesystem.Blocks) * blockSize
		report.FilesystemFreeBytes = int64(filesystem.Bavail) * blockSize
		report.FilesystemUsedBytes = int64(filesystem.Blocks-filesystem.Bfree) * blockSize
	}
	s.diskUsage.loadedAt = now
	s.diskUsage.report = report
	s.diskUsage.byTitle = byTitle
	s.diskUsage.loaded = true
	return report, byTitle, nil
}
