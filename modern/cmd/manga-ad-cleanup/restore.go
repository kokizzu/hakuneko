package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
	"github.com/kokizzu/hakuneko-modern/presentation"
)

type restoreRewriteResult struct {
	TempPath      string
	ArchiveSHA256 string
	ArchiveBytes  int64
	PageCount     int
}

func restoreRemovedAds(ctx context.Context, store *model.Store, databasePath, root, requestedArchive string, all bool) error {
	rootPath, err := canonicalDirectory(root)
	if err != nil {
		return fmt.Errorf("resolve download root: %w", err)
	}
	if strings.TrimSpace(requestedArchive) == "" && !all {
		return errors.New("restore requires --archive PATH or --all")
	}
	manifestPath := filepath.Join(rootPath, "_ads", "restore-manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read restore manifest: %w", err)
	}
	var manifest model.AdImageRestoreManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("decode restore manifest: %w", err)
	}
	if manifest.FormatVersion != 1 {
		return fmt.Errorf("unsupported restore manifest version %d", manifest.FormatVersion)
	}
	selectedArchive := ""
	if requestedArchive != "" {
		selectedArchive, _, err = safeArchivePath(rootPath, requestedArchive)
		if err != nil {
			return fmt.Errorf("resolve requested archive: %w", err)
		}
	}
	groups := make(map[string][]model.AdImageRemovedPage)
	selectedRecords := 0
	for _, record := range manifest.RemovedPages {
		if !record.RestoredAt.IsZero() {
			continue
		}
		archivePath := filepath.Join(rootPath, filepath.FromSlash(record.ArchivePath))
		archivePath, _, err = safeArchivePath(rootPath, archivePath)
		if err != nil {
			return fmt.Errorf("manifest archive %q: %w", record.ArchivePath, err)
		}
		if selectedArchive != "" && archivePath != selectedArchive {
			continue
		}
		if err := verifyRestoreImage(rootPath, record); err != nil {
			return fmt.Errorf("verify restore image for %s entry %d: %w", record.ArchivePath, record.EntryIndex, err)
		}
		groups[archivePath] = append(groups[archivePath], record)
		selectedRecords++
	}
	if len(groups) == 0 {
		return errors.New("no unrestored records matched the requested archive")
	}
	paths := make([]string, 0, len(groups))
	for path, records := range groups {
		hash, err := fileSHA256(path)
		if err != nil {
			return fmt.Errorf("hash %s: %w", path, err)
		}
		for _, record := range records {
			if hash != record.ArchiveAfterSHA256 && (record.RestorePendingArchiveSHA256 == "" || hash != record.RestorePendingArchiveSHA256) {
				return fmt.Errorf("%s no longer matches either the cleaned or pending restore hash", path)
			}
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if err := restoreOneArchive(ctx, store, databasePath, rootPath, path, groups[path]); err != nil {
			return fmt.Errorf("restore %s: %w", path, err)
		}
	}
	fmt.Printf("restored %d ad pages across %d archives\n", selectedRecords, len(paths))
	return nil
}

func restoreOneArchive(ctx context.Context, store *model.Store, databasePath, root, archivePath string, records []model.AdImageRemovedPage) error {
	currentHash, err := fileSHA256(archivePath)
	if err != nil {
		return err
	}
	for _, record := range records {
		if currentHash == record.RestorePendingArchiveSHA256 && record.RestorePendingArchiveSHA256 != "" {
			return finalizeRestoredArchive(ctx, store, databasePath, root, archivePath, records, currentHash)
		}
	}
	for _, record := range records {
		if currentHash != record.ArchiveAfterSHA256 {
			return errors.New("archive changed after ad-page removal")
		}
	}
	result, err := stagedRestoreArchive(root, archivePath, records)
	if err != nil {
		return err
	}
	if err := setRestorePending(ctx, store, root, records, result.ArchiveSHA256, result.TempPath); err != nil {
		_ = os.Remove(result.TempPath)
		return fmt.Errorf("checkpoint restored archive: %w", err)
	}
	currentHash, err = fileSHA256(archivePath)
	if err != nil || currentHash != records[0].ArchiveAfterSHA256 {
		return errors.New("archive changed immediately before restore replacement")
	}
	if err := os.Rename(result.TempPath, archivePath); err != nil {
		return fmt.Errorf("atomically restore archive: %w", err)
	}
	return finalizeRestoredArchive(ctx, store, databasePath, root, archivePath, records, result.ArchiveSHA256)
}

func stagedRestoreArchive(root, archivePath string, records []model.AdImageRemovedPage) (restoreRewriteResult, error) {
	if len(records) == 0 {
		return restoreRewriteResult{}, errors.New("restore record group is empty")
	}
	for _, record := range records {
		if record.RestorePendingArchiveSHA256 != "" && record.RestorePendingPath != "" {
			stagedPath := filepath.Clean(record.RestorePendingPath)
			if filepath.Dir(stagedPath) != filepath.Dir(archivePath) || !strings.HasPrefix(filepath.Base(stagedPath), ".hakuneko-ad-restore-") || !strings.HasSuffix(stagedPath, ".tmp") {
				return restoreRewriteResult{}, errors.New("checkpointed restore path is outside the archive directory")
			}
			info, err := os.Lstat(stagedPath)
			if err == nil {
				if !info.Mode().IsRegular() || info.Size() <= 0 {
					return restoreRewriteResult{}, errors.New("checkpointed restore archive is not a regular file")
				}
				hash, err := fileSHA256(stagedPath)
				if err != nil || hash != record.RestorePendingArchiveSHA256 {
					return restoreRewriteResult{}, errors.New("checkpointed restore archive hash changed")
				}
				pages, err := domain.CountCBZPages(stagedPath)
				if err != nil {
					return restoreRewriteResult{}, err
				}
				return restoreRewriteResult{TempPath: stagedPath, ArchiveSHA256: hash, ArchiveBytes: info.Size(), PageCount: pages}, nil
			}
			if !errors.Is(err, os.ErrNotExist) {
				return restoreRewriteResult{}, err
			}
		}
	}
	result, err := rewriteArchiveWithRestoredAds(root, archivePath, records)
	if err != nil {
		return result, err
	}
	for _, record := range records {
		if record.RestorePendingArchiveSHA256 != "" && result.ArchiveSHA256 != record.RestorePendingArchiveSHA256 {
			_ = os.Remove(result.TempPath)
			return restoreRewriteResult{}, errors.New("re-created restore archive differs from its checkpointed hash")
		}
	}
	return result, nil
}

func rewriteArchiveWithRestoredAds(root, archivePath string, records []model.AdImageRemovedPage) (restoreRewriteResult, error) {
	var result restoreRewriteResult
	currentHash, err := fileSHA256(archivePath)
	if err != nil {
		return result, err
	}
	for _, record := range records {
		if currentHash != record.ArchiveAfterSHA256 {
			return result, errors.New("archive does not match the manifest post-cleanup hash")
		}
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return result, err
	}
	defer archive.Close()
	pageCount, err := domain.CountCBZPages(archivePath)
	if err != nil {
		return result, err
	}
	entriesByIndex := make(map[int]model.AdImageRemovedPage, len(records))
	for _, record := range records {
		if record.EntryIndex < 0 || record.EntryIndex >= len(archive.File)+len(records) {
			return result, fmt.Errorf("original entry index %d is invalid", record.EntryIndex)
		}
		if _, duplicate := entriesByIndex[record.EntryIndex]; duplicate {
			return result, fmt.Errorf("duplicate original entry index %d", record.EntryIndex)
		}
		entriesByIndex[record.EntryIndex] = record
		if err := verifyRestoreImage(root, record); err != nil {
			return result, err
		}
	}
	info, err := os.Stat(archivePath)
	if err != nil {
		return result, err
	}
	temporary, err := os.CreateTemp(filepath.Dir(archivePath), ".hakuneko-ad-restore-*.tmp")
	if err != nil {
		return result, err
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
		return result, err
	}
	currentIndex := 0
	originalEntryCount := len(archive.File) + len(records)
	for originalIndex := 0; originalIndex < originalEntryCount; originalIndex++ {
		if record, restore := entriesByIndex[originalIndex]; restore {
			contents, err := readRestoreImage(root, record)
			if err != nil {
				_ = writer.Close()
				_ = temporary.Close()
				return result, err
			}
			header := restoreZipHeader(record)
			destination, err := writer.CreateHeader(&header)
			if err != nil {
				_ = writer.Close()
				_ = temporary.Close()
				return result, fmt.Errorf("create restored ad entry: %w", err)
			}
			if _, err := destination.Write(contents); err != nil {
				_ = writer.Close()
				_ = temporary.Close()
				return result, fmt.Errorf("write restored ad entry: %w", err)
			}
			continue
		}
		if currentIndex >= len(archive.File) {
			_ = writer.Close()
			_ = temporary.Close()
			return result, errors.New("restore positions exceed current archive entries")
		}
		entry := archive.File[currentIndex]
		currentIndex++
		header := entry.FileHeader
		compressed, err := entry.OpenRaw()
		if err != nil {
			_ = writer.Close()
			_ = temporary.Close()
			return result, err
		}
		destination, err := writer.CreateRaw(&header)
		if err != nil {
			_ = writer.Close()
			_ = temporary.Close()
			return result, err
		}
		if _, err := io.Copy(destination, compressed); err != nil {
			_ = writer.Close()
			_ = temporary.Close()
			return result, err
		}
	}
	if currentIndex != len(archive.File) {
		_ = writer.Close()
		_ = temporary.Close()
		return result, errors.New("restore did not retain every current archive entry")
	}
	if err := writer.Close(); err != nil {
		_ = temporary.Close()
		return result, err
	}
	if err := temporary.Chmod(info.Mode().Perm()); err != nil {
		_ = temporary.Close()
		return result, err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return result, err
	}
	if err := temporary.Close(); err != nil {
		return result, err
	}
	result.PageCount, err = domain.CountCBZPages(result.TempPath)
	if err != nil || result.PageCount != pageCount+len(records) {
		return result, fmt.Errorf("restored page count verification failed: got %d, expected %d (%v)", result.PageCount, pageCount+len(records), err)
	}
	result.ArchiveSHA256, err = fileSHA256(result.TempPath)
	if err != nil {
		return result, err
	}
	stageInfo, err := os.Stat(result.TempPath)
	if err != nil {
		return result, err
	}
	result.ArchiveBytes = stageInfo.Size()
	keepTemporary = true
	return result, nil
}

func restoreZipHeader(record model.AdImageRemovedPage) zip.FileHeader {
	metadata := record.EntryMetadata
	header := zip.FileHeader{
		Name: record.EntryName, Method: metadata.Method, Modified: metadata.Modified,
		ModifiedDate: metadata.ModifiedDate, ModifiedTime: metadata.ModifiedTime,
		Comment: metadata.Comment, Extra: append([]byte(nil), metadata.Extra...), NonUTF8: metadata.NonUTF8,
		CreatorVersion: metadata.CreatorVersion, ReaderVersion: metadata.ReaderVersion, Flags: metadata.Flags,
		ExternalAttrs: metadata.ExternalAttrs,
	}
	if header.Method != zip.Store && header.Method != zip.Deflate {
		header.Method = zip.Deflate
	}
	return header
}

func verifyRestoreImage(root string, record model.AdImageRemovedPage) error {
	copyPath, err := safeAdCopyPath(root, record.CopyPath)
	if err != nil {
		return err
	}
	info, err := os.Lstat(copyPath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("preserved ad image is not a regular file")
	}
	hash, err := fileSHA256(copyPath)
	if err != nil {
		return err
	}
	if hash != record.ImageSHA256 {
		return errors.New("preserved ad image SHA-256 does not match the restore record")
	}
	return nil
}

func readRestoreImage(root string, record model.AdImageRemovedPage) ([]byte, error) {
	copyPath, err := safeAdCopyPath(root, record.CopyPath)
	if err != nil {
		return nil, err
	}
	contents, err := os.ReadFile(copyPath)
	if err != nil {
		return nil, err
	}
	if bytesSHA256(contents) != record.ImageSHA256 || crc32.ChecksumIEEE(contents) != record.EntryCRC32 {
		return nil, errors.New("preserved ad image bytes fail restore hash or CRC validation")
	}
	return contents, nil
}

func setRestorePending(ctx context.Context, store *model.Store, root string, records []model.AdImageRemovedPage, afterHash, stagedPath string) error {
	return domain.UpdateAdImageRestoreManifest(ctx, store, root, func(manifest *model.AdImageRestoreManifest) error {
		updated := 0
		for index := range manifest.RemovedPages {
			for _, target := range records {
				if manifest.RemovedPages[index].ArchivePath == target.ArchivePath && manifest.RemovedPages[index].EntryIndex == target.EntryIndex && manifest.RemovedPages[index].ImageSHA256 == target.ImageSHA256 {
					manifest.RemovedPages[index].RestorePendingArchiveSHA256 = afterHash
					manifest.RemovedPages[index].RestorePendingPath = stagedPath
					updated++
				}
			}
		}
		if updated != len(records) {
			return fmt.Errorf("updated %d of %d restore records", updated, len(records))
		}
		return nil
	})
}

func finalizeRestoredArchive(ctx context.Context, store *model.Store, databasePath, root, archivePath string, records []model.AdImageRemovedPage, expectedHash string) error {
	currentHash, err := fileSHA256(archivePath)
	if err != nil || currentHash != expectedHash {
		return errors.New("archive does not match the pending restored hash")
	}
	pageCount, err := domain.CountCBZPages(archivePath)
	if err != nil {
		return err
	}
	info, err := os.Stat(archivePath)
	if err != nil {
		return err
	}
	refsByPath, err := chapterReferencesByArchive(ctx, store, root)
	if err != nil {
		return err
	}
	refs := refsByPath[filepath.Clean(archivePath)]
	if len(refs) > 0 {
		updates := make([]model.DownloadedChapterArchiveStats, 0, len(refs))
		for _, ref := range refs {
			updates = append(updates, model.DownloadedChapterArchiveStats{
				Connector: ref.Connector, MangaID: ref.MangaID, TitleKey: ref.TitleKey, Path: ref.Path,
				PageCount: pageCount, FileSizeBytes: info.Size(),
			})
		}
		if err := store.UpdateDownloadedChapterArchiveStats(ctx, updates); err != nil {
			return fmt.Errorf("update downloaded chapter page counts and sizes: %w", err)
		}
		for _, ref := range refs {
			if err := presentation.InvalidateMangaCoverCache(databasePath, ref.Connector, ref.MangaID); err != nil {
				return fmt.Errorf("invalidate cover %s/%s: %w", ref.Connector, ref.MangaID, err)
			}
		}
	}
	relative, err := filepath.Rel(root, archivePath)
	if err != nil {
		return err
	}
	relative = filepath.ToSlash(relative)
	return domain.UpdateAdImageRestoreManifest(ctx, store, root, func(manifest *model.AdImageRestoreManifest) error {
		updated := 0
		for index := range manifest.RemovedPages {
			record := &manifest.RemovedPages[index]
			if record.ArchivePath == relative && record.RestorePendingArchiveSHA256 == expectedHash && record.RestoredAt.IsZero() {
				record.RestoredAt = time.Now().UTC()
				record.RestoredArchiveSHA256 = expectedHash
				record.RestorePendingArchiveSHA256 = ""
				record.RestorePendingPath = ""
				updated++
			}
		}
		if updated != len(records) {
			return fmt.Errorf("finalized %d of %d restore records", updated, len(records))
		}
		return nil
	})
}
