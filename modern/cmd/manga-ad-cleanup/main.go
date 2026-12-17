package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kokizzu/hakuneko-modern/domain"
)

type archivePlanItem struct {
	ArchivePath        string             `json:"archivePath"`
	ArchiveSHA256      string             `json:"archiveSha256"`
	ArchiveBytes       int64              `json:"archiveBytes"`
	ArchiveModTimeNS   int64              `json:"archiveModTimeNs"`
	BeforePageCount    int                `json:"beforePageCount,omitempty"`
	AfterPageCount     int                `json:"afterPageCount,omitempty"`
	AfterArchiveSHA256 string             `json:"afterArchiveSha256,omitempty"`
	AfterArchiveBytes  int64              `json:"afterArchiveBytes,omitempty"`
	StagedPath         string             `json:"stagedPath,omitempty"`
	State              string             `json:"state"`
	DatabaseUpdateNote string             `json:"databaseUpdateNote,omitempty"`
	DatabaseRefs       []chapterReference `json:"databaseRefs,omitempty"`
	Matches            []removalEntry     `json:"matches"`
}

type removalEntry struct {
	Index    int           `json:"index"`
	Name     string        `json:"name"`
	CRC32    uint32        `json:"crc32"`
	Size     int64         `json:"size"`
	SHA256   string        `json:"sha256"`
	CopyPath string        `json:"copyPath"`
	Metadata entryMetadata `json:"metadata,omitempty"`
}

type entryMetadata struct {
	Method         uint16 `json:"method,omitempty"`
	ModifiedUnix   int64  `json:"modifiedUnix,omitempty"`
	ModifiedDate   uint16 `json:"modifiedDate,omitempty"`
	ModifiedTime   uint16 `json:"modifiedTime,omitempty"`
	Comment        string `json:"comment,omitempty"`
	Extra          []byte `json:"extra,omitempty"`
	NonUTF8        bool   `json:"nonUtf8,omitempty"`
	CreatorVersion uint16 `json:"creatorVersion,omitempty"`
	ReaderVersion  uint16 `json:"readerVersion,omitempty"`
	Flags          uint16 `json:"flags,omitempty"`
	ExternalAttrs  uint32 `json:"externalAttrs,omitempty"`
}

type chapterReference struct {
	Connector string `json:"connector"`
	MangaID   string `json:"mangaId"`
	TitleKey  string `json:"titleKey"`
	Path      string `json:"path"`
}

type archiveRewriteResult struct {
	TempPath       string
	ArchiveSHA256  string
	ArchiveBytes   int64
	PageCount      int
	RemovedCount   int
	RemovedEntries []removalEntry
}

func rewriteArchiveWithoutAds(root string, item archivePlanItem) (archiveRewriteResult, error) {
	var result archiveRewriteResult
	if strings.TrimSpace(item.ArchivePath) == "" || item.ArchiveSHA256 == "" || len(item.Matches) == 0 {
		return result, errors.New("archive path, reviewed hash, and at least one ad match are required")
	}
	archiveHash, err := fileSHA256(item.ArchivePath)
	if err != nil {
		return result, fmt.Errorf("hash source archive: %w", err)
	}
	if archiveHash != item.ArchiveSHA256 {
		return result, errors.New("source archive no longer matches its reviewed SHA-256")
	}
	archive, err := zip.OpenReader(item.ArchivePath)
	if err != nil {
		return result, fmt.Errorf("open source archive: %w", err)
	}
	defer archive.Close()
	sourceInfo, err := os.Stat(item.ArchivePath)
	if err != nil {
		return result, fmt.Errorf("stat source archive: %w", err)
	}
	if (item.ArchiveBytes > 0 && sourceInfo.Size() != item.ArchiveBytes) || (item.ArchiveModTimeNS != 0 && sourceInfo.ModTime().UnixNano() != item.ArchiveModTimeNS) {
		return result, errors.New("source archive size or modification time differs from the reviewed plan")
	}
	matchByIndex := make(map[int]removalEntry, len(item.Matches))
	for _, match := range item.Matches {
		if match.Index < 0 || match.Index >= len(archive.File) {
			return result, fmt.Errorf("planned entry index %d is outside the archive", match.Index)
		}
		if _, exists := matchByIndex[match.Index]; exists {
			return result, fmt.Errorf("planned entry index %d is duplicated", match.Index)
		}
		matchByIndex[match.Index] = match
	}
	beforePages, err := domain.CountCBZPages(item.ArchivePath)
	if err != nil {
		return result, fmt.Errorf("count source pages: %w", err)
	}
	if item.BeforePageCount > 0 && item.BeforePageCount != beforePages {
		return result, fmt.Errorf("source archive page count changed from reviewed %d to %d", item.BeforePageCount, beforePages)
	}

	temporary, err := os.CreateTemp(filepath.Dir(item.ArchivePath), ".hakuneko-ad-cleanup-*.tmp")
	if err != nil {
		return result, fmt.Errorf("create staged archive: %w", err)
	}
	result.TempPath = temporary.Name()
	keepTemporary := false
	defer func() {
		if !keepTemporary {
			_ = os.Remove(result.TempPath)
		}
	}()
	writer := zip.NewWriter(temporary)
	if err := writer.SetComment(archive.Comment); err != nil {
		_ = temporary.Close()
		return result, fmt.Errorf("preserve archive comment: %w", err)
	}
	removed := make([]removalEntry, 0, len(matchByIndex))
	for index, entry := range archive.File {
		if match, remove := matchByIndex[index]; remove {
			if entry.Name != match.Name || entry.CRC32 != match.CRC32 || int64(entry.UncompressedSize64) != match.Size {
				_ = writer.Close()
				_ = temporary.Close()
				return result, fmt.Errorf("archive entry %d metadata differs from the reviewed plan", index)
			}
			if err := verifyPlannedAdEntry(root, entry, match); err != nil {
				_ = writer.Close()
				_ = temporary.Close()
				return result, fmt.Errorf("verify confirmed ad entry %d: %w", index, err)
			}
			match.Metadata = metadataFromZipHeader(entry.FileHeader)
			removed = append(removed, match)
			continue
		}
		header := entry.FileHeader
		compressed, err := entry.OpenRaw()
		if err != nil {
			_ = writer.Close()
			_ = temporary.Close()
			return result, fmt.Errorf("open raw entry %q: %w", entry.Name, err)
		}
		destination, err := writer.CreateRaw(&header)
		if err != nil {
			_ = writer.Close()
			_ = temporary.Close()
			return result, fmt.Errorf("copy raw entry header %q: %w", entry.Name, err)
		}
		if _, err := io.Copy(destination, compressed); err != nil {
			_ = writer.Close()
			_ = temporary.Close()
			return result, fmt.Errorf("copy raw entry data %q: %w", entry.Name, err)
		}
	}
	if len(removed) != len(matchByIndex) {
		_ = writer.Close()
		_ = temporary.Close()
		return result, errors.New("not all reviewed ad entries were found")
	}
	if err := writer.Close(); err != nil {
		_ = temporary.Close()
		return result, fmt.Errorf("finish staged archive: %w", err)
	}
	if err := temporary.Chmod(sourceInfo.Mode().Perm()); err != nil {
		_ = temporary.Close()
		return result, fmt.Errorf("preserve archive permissions: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return result, fmt.Errorf("sync staged archive: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return result, fmt.Errorf("close staged archive: %w", err)
	}
	pageCount, err := domain.CountCBZPages(result.TempPath)
	if err != nil {
		return result, fmt.Errorf("verify staged archive pages: %w", err)
	}
	expectedPages := beforePages - len(removed)
	if expectedPages < 0 || pageCount != expectedPages || (item.AfterPageCount > 0 && pageCount != item.AfterPageCount) {
		return result, fmt.Errorf("staged page count is %d; expected %d", pageCount, expectedPages)
	}
	result.ArchiveSHA256, err = fileSHA256(result.TempPath)
	if err != nil {
		return result, fmt.Errorf("hash staged archive: %w", err)
	}
	stagedInfo, err := os.Stat(result.TempPath)
	if err != nil {
		return result, fmt.Errorf("stat staged archive: %w", err)
	}
	result.ArchiveBytes = stagedInfo.Size()
	result.PageCount = pageCount
	result.RemovedCount = len(removed)
	result.RemovedEntries = removed
	keepTemporary = true
	return result, nil
}

func verifyPlannedAdEntry(root string, entry *zip.File, match removalEntry) error {
	if match.Size < 0 || match.CopyPath == "" || len(match.SHA256) != 64 {
		return errors.New("reviewed entry has incomplete size, hash, or preserved-copy path")
	}
	copyPath, err := safeAdCopyPath(root, match.CopyPath)
	if err != nil {
		return err
	}
	copyInfo, err := os.Lstat(copyPath)
	if err != nil {
		return fmt.Errorf("inspect preserved image copy: %w", err)
	}
	if !copyInfo.Mode().IsRegular() || copyInfo.Size() != match.Size {
		return errors.New("preserved image copy is not a regular file with the reviewed size")
	}
	copyHash, err := fileSHA256(copyPath)
	if err != nil {
		return fmt.Errorf("hash preserved image copy: %w", err)
	}
	if copyHash != match.SHA256 {
		return errors.New("preserved image copy does not match the reviewed image hash")
	}
	reader, err := entry.Open()
	if err != nil {
		return err
	}
	hash := sha256.New()
	count, readErr := io.Copy(hash, io.LimitReader(reader, match.Size+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		return errors.Join(readErr, closeErr)
	}
	if count != match.Size || hex.EncodeToString(hash.Sum(nil)) != match.SHA256 {
		return errors.New("archive entry bytes do not match the reviewed image hash and size")
	}
	return nil
}

func safeAdCopyPath(root, relative string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(relative))
	if filepath.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("preserved image path is not a safe relative path")
	}
	adsRoot := filepath.Join(root, "_ads")
	copyPath := filepath.Join(adsRoot, clean)
	resolvedRoot, err := filepath.EvalSymlinks(adsRoot)
	if err != nil {
		return "", fmt.Errorf("resolve preserved image directory: %w", err)
	}
	resolvedCopy, err := filepath.EvalSymlinks(copyPath)
	if err != nil {
		return "", fmt.Errorf("resolve preserved image copy: %w", err)
	}
	resolvedRelative, err := filepath.Rel(resolvedRoot, resolvedCopy)
	if err != nil || resolvedRelative == ".." || strings.HasPrefix(resolvedRelative, ".."+string(filepath.Separator)) || filepath.IsAbs(resolvedRelative) {
		return "", errors.New("preserved image copy escapes the _ads directory")
	}
	return resolvedCopy, nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
