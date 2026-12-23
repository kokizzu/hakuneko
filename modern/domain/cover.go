package domain

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
)

const maxDownloadedCoverPageBytes = 80 << 20

var ErrNoDownloadedChapterCover = errors.New("no downloaded chapter archive is available for a cover")

// FetchDownloadedMangaCoverImage reads the first image from the earliest
// naturally ordered downloaded chapter. It never contacts a manga source.
func (s *Scanner) FetchDownloadedMangaCoverImage(ctx context.Context, bookmark model.Bookmark) ([]byte, error) {
	if s.store == nil {
		return nil, errors.New("bookmark store is unavailable")
	}
	chapters, err := s.store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return nil, fmt.Errorf("list downloaded chapters for cover: %w", err)
	}
	if len(chapters) == 0 {
		return nil, ErrNoDownloadedChapterCover
	}
	sort.SliceStable(chapters, func(i, j int) bool {
		if comparison := model.CompareChapterTitles(chapters[i].Title, chapters[j].Title); comparison != 0 {
			return comparison < 0
		}
		leftLanguage := downloadedCoverLanguagePriority(chapters[i].TitleKey)
		rightLanguage := downloadedCoverLanguagePriority(chapters[j].TitleKey)
		if leftLanguage != rightLanguage {
			return leftLanguage < rightLanguage
		}
		return chapters[i].TitleKey < chapters[j].TitleKey
	})

	var lastErr error
	for _, chapter := range chapters {
		data, err := s.readDownloadedChapterCover(chapter.Path)
		if err == nil {
			return data, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("read first image from downloaded chapters: %w", lastErr)
}

func (s *Scanner) fetchDownloadedChapterCover(ctx context.Context, bookmark model.Bookmark, chapter Chapter) ([]byte, error) {
	if s.store == nil {
		return nil, errors.New("bookmark store is unavailable")
	}
	chapters, err := s.store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return nil, fmt.Errorf("list downloaded chapters for cover: %w", err)
	}
	titleKey := ChapterTitleKey(chapter.Title, chapter.Language)
	for _, downloaded := range chapters {
		if downloaded.TitleKey != titleKey {
			continue
		}
		return s.readDownloadedChapterCover(downloaded.Path)
	}
	return nil, ErrNoDownloadedChapterCover
}

func (s *Scanner) fetchDownloadedChapterCoverByTitleKey(ctx context.Context, bookmark model.Bookmark, titleKey string) ([]byte, error) {
	chapters, err := s.store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return nil, fmt.Errorf("list downloaded chapters for cover: %w", err)
	}
	for _, chapter := range chapters {
		if chapter.TitleKey == titleKey {
			return s.readDownloadedChapterCover(chapter.Path)
		}
	}
	return nil, ErrNoDownloadedChapterCover
}

func downloadedCoverLanguagePriority(titleKey string) int {
	_, language, found := strings.Cut(strings.ToLower(titleKey), " lang ")
	if !found {
		return 2
	}
	switch strings.TrimSpace(language) {
	case "en", "english":
		return 0
	case "id", "indonesian":
		return 1
	default:
		return 2
	}
}

func (s *Scanner) readDownloadedChapterCover(path string) ([]byte, error) {
	resolved, info, err := s.safeDownloadedCoverPath(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return readFirstDownloadedDirectoryImage(resolved)
	}
	archive, err := zip.OpenReader(resolved)
	if err != nil {
		return nil, fmt.Errorf("open downloaded chapter archive: %w", err)
	}
	defer archive.Close()
	entries := make([]*zip.File, 0, len(archive.File))
	for _, entry := range archive.File {
		if IsImageArchiveEntry(entry) {
			entries = append(entries, entry)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return model.CompareChapterTitles(entries[i].Name, entries[j].Name) < 0
	})
	for _, entry := range entries {
		reader, err := entry.Open()
		if err != nil {
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(reader, maxDownloadedCoverPageBytes+1))
		closeErr := reader.Close()
		if readErr != nil {
			continue
		}
		if closeErr != nil {
			continue
		}
		if len(data) > maxDownloadedCoverPageBytes {
			return nil, fmt.Errorf("downloaded cover page exceeds %d MiB", maxDownloadedCoverPageBytes>>20)
		}
		if len(data) == 0 {
			continue
		}
		return data, nil
	}
	return nil, errors.New("downloaded chapter archive contains no readable image page")
}

func readFirstDownloadedDirectoryImage(root string) ([]byte, error) {
	paths := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if isChapterPageImage(entry.Name()) || isLocalImageData(path) {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list downloaded chapter images: %w", err)
	}
	sort.SliceStable(paths, func(i, j int) bool {
		left, _ := filepath.Rel(root, paths[i])
		right, _ := filepath.Rel(root, paths[j])
		return model.CompareChapterTitles(filepath.ToSlash(left), filepath.ToSlash(right)) < 0
	})
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.Size() == 0 {
			continue
		}
		if info.Size() > maxDownloadedCoverPageBytes {
			return nil, fmt.Errorf("downloaded cover page exceeds %d MiB", maxDownloadedCoverPageBytes>>20)
		}
		data, err := os.ReadFile(path)
		if err == nil {
			return data, nil
		}
	}
	return nil, errors.New("downloaded chapter directory contains no readable image page")
}

func (s *Scanner) safeDownloadedCoverPath(path string) (string, os.FileInfo, error) {
	root, err := filepath.EvalSymlinks(s.downloadDir)
	if err != nil {
		root, err = filepath.Abs(s.downloadDir)
	}
	if err != nil {
		return "", nil, fmt.Errorf("resolve download directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, fmt.Errorf("resolve downloaded chapter: %w", err)
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", nil, errors.New("downloaded chapter path escapes the configured download directory")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return "", nil, errors.New("downloaded chapter is not a regular archive or directory")
	}
	return resolved, info, nil
}
