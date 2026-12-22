package domain

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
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
			if isChapterPageImage(entry.Name()) || isLocalImageData(entryPath) {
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
		if IsImageArchiveEntry(entry) {
			count++
		}
	}
	return count, nil
}

// ArchivePageSequenceDigest hashes the ordered image bytes in a CBZ archive.
// Non-image entries and ZIP metadata are ignored so byte-identical manga pages
// can be recognized even when they were packed with different archive names or
// comments. Page order and each page's length are included in the digest.
func ArchivePageSequenceDigest(path string) (string, int, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return "", 0, err
	}
	defer archive.Close()
	sequenceHash := sha256.New()
	pageCount := 0
	for _, entry := range archive.File {
		if !IsImageArchiveEntry(entry) {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			return "", pageCount, fmt.Errorf("open image entry %q: %w", entry.Name, err)
		}
		pageHash := sha256.New()
		pageBytes, copyErr := io.Copy(pageHash, reader)
		closeErr := reader.Close()
		if copyErr != nil {
			return "", pageCount, fmt.Errorf("read image entry %q: %w", entry.Name, copyErr)
		}
		if closeErr != nil {
			return "", pageCount, fmt.Errorf("close image entry %q: %w", entry.Name, closeErr)
		}
		_, _ = fmt.Fprintf(sequenceHash, "%d:", pageBytes)
		_, _ = sequenceHash.Write(pageHash.Sum(nil))
		pageCount++
	}
	return hex.EncodeToString(sequenceHash.Sum(nil)), pageCount, nil
}

// IsImageArchiveEntry recognizes a chapter image by its filename or the
// signature bytes in its archive member. Some older CBZ imports have no image
// extension, but remain readable from their content type.
func IsImageArchiveEntry(entry *zip.File) bool {
	if entry == nil || entry.FileInfo().IsDir() {
		return false
	}
	if isChapterPageImage(entry.Name) {
		return true
	}
	reader, err := entry.Open()
	if err != nil {
		return false
	}
	defer reader.Close()
	header := make([]byte, 32)
	n, _ := io.ReadFull(reader, header)
	return isImageData(header[:n])
}

func isLocalImageData(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	header := make([]byte, 32)
	n, _ := io.ReadFull(file, header)
	return isImageData(header[:n])
}

func isImageData(data []byte) bool {
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return true
	}
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return true
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return true
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return true
	}
	if len(data) >= 2 && string(data[:2]) == "BM" {
		return true
	}
	return len(data) >= 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis")
}

func isChapterPageImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".avif", ".bmp", ".gif", ".jpeg", ".jpg", ".png", ".webp":
		return true
	default:
		return false
	}
}
