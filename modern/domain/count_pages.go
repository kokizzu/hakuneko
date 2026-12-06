package domain

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
)

// CountCBZPages counts image files in a chapter archive without extracting it.
// Some imported libraries store chapter pages as directories, which are
// counted recursively using the same image extensions.
func CountCBZPages(path string) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if info.IsDir() {
		count := 0
		err := filepath.WalkDir(path, func(entryPath string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			if isChapterPageImage(entry.Name()) {
				count++
			}
			return nil
		})
		return count, err
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return 0, err
	}
	defer archive.Close()
	count := 0
	for _, entry := range archive.File {
		if !entry.FileInfo().IsDir() && isChapterPageImage(entry.Name) {
			count++
		}
	}
	return count, nil
}

func isChapterPageImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".avif", ".bmp", ".gif", ".jpeg", ".jpg", ".png", ".webp":
		return true
	default:
		return false
	}
}
