package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
)

const adRestoreManifestVersion = 1

func (s *Scanner) appendRemovedAdPageRecords(ctx context.Context, archivePath, archiveAfterSHA256 string, removed []model.AdImageRemovedPage) error {
	if len(removed) == 0 {
		return nil
	}

	s.adManifestMu.Lock()
	defer s.adManifestMu.Unlock()
	return AppendAdImageRestoreRecords(ctx, s.store, s.downloadDir, archivePath, archiveAfterSHA256, removed)
}

func AppendAdImageRestoreRecords(ctx context.Context, store *model.Store, downloadRoot, archivePath, archiveAfterSHA256 string, removed []model.AdImageRemovedPage) error {
	if len(removed) == 0 {
		return nil
	}
	if store == nil {
		return errors.New("library store is required to lock the ad restore manifest")
	}
	root, err := filepath.Abs(downloadRoot)
	if err != nil {
		return fmt.Errorf("resolve manga download root: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve manga download root symlinks: %w", err)
	}
	archivePath, err = filepath.Abs(archivePath)
	if err != nil {
		return fmt.Errorf("resolve downloaded archive path: %w", err)
	}
	relativeArchivePath, err := filepath.Rel(root, archivePath)
	if err != nil || relativeArchivePath == ".." || strings.HasPrefix(relativeArchivePath, ".."+string(filepath.Separator)) {
		return fmt.Errorf("archive path is outside the manga download root: %s", archivePath)
	}
	relativeArchivePath = filepath.ToSlash(relativeArchivePath)
	archiveBeforeSHA256 := removed[0].ArchiveSHA256
	for _, record := range removed {
		if record.ArchiveSHA256 != archiveBeforeSHA256 {
			return errors.New("removed ad records disagree on the pre-cleanup archive hash")
		}
	}
	return UpdateAdImageRestoreManifest(ctx, store, root, func(manifest *model.AdImageRestoreManifest) error {
		for index := range manifest.RemovedPages {
			existing := &manifest.RemovedPages[index]
			if existing.ArchivePath != relativeArchivePath || !existing.RestoredAt.IsZero() {
				continue
			}
			if existing.RestorePendingArchiveSHA256 != "" || existing.RestorePendingPath != "" {
				return fmt.Errorf("cannot append an ad removal while restore is pending for %s", relativeArchivePath)
			}
			// A later exact ad removal can extend the same archive's restore
			// chain. Accept an already-updated hash so apply can resume after a
			// crash between the manifest checkpoint and archive replacement.
			if archiveBeforeSHA256 == "" || (existing.ArchiveAfterSHA256 != archiveBeforeSHA256 && existing.ArchiveAfterSHA256 != archiveAfterSHA256) {
				return fmt.Errorf("existing restore record for %s does not match the pre-cleanup archive", relativeArchivePath)
			}
			existing.ArchiveAfterSHA256 = archiveAfterSHA256
		}
		for _, record := range removed {
			if err := verifyAdBackupCopy(root, record); err != nil {
				return fmt.Errorf("verify preserved ad image copy: %w", err)
			}
			record.ArchivePath = relativeArchivePath
			record.ArchiveAfterSHA256 = archiveAfterSHA256
			duplicateIndex := -1
			for index, existing := range manifest.RemovedPages {
				if existing.ArchivePath == record.ArchivePath && existing.EntryIndex == record.EntryIndex && existing.ImageSHA256 == record.ImageSHA256 {
					duplicateIndex = index
					break
				}
			}
			if duplicateIndex >= 0 {
				manifest.RemovedPages[duplicateIndex] = record
			} else {
				manifest.RemovedPages = append(manifest.RemovedPages, record)
			}
		}
		return nil
	})
}

// UpdateAdImageRestoreManifest applies a small manifest mutation while holding
// the library's SQLite writer lock, so the live downloader cannot overwrite a
// concurrent maintenance update.
func UpdateAdImageRestoreManifest(ctx context.Context, store *model.Store, downloadRoot string, update func(*model.AdImageRestoreManifest) error) error {
	if store == nil || update == nil {
		return errors.New("library store and manifest update callback are required")
	}
	root, err := filepath.Abs(downloadRoot)
	if err != nil {
		return fmt.Errorf("resolve manga download root: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve manga download root symlinks: %w", err)
	}
	manifestPath := filepath.Join(root, "_ads", "restore-manifest.json")
	return store.WithAdImageRestoreManifestLock(ctx, func() error {
		info, err := os.Lstat(manifestPath)
		if err != nil {
			return fmt.Errorf("inspect ad restore manifest: %w", err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("ad restore manifest is not a regular file: %s", manifestPath)
		}
		contents, err := os.ReadFile(manifestPath)
		if err != nil {
			return fmt.Errorf("read ad restore manifest: %w", err)
		}
		var manifest model.AdImageRestoreManifest
		if err := json.Unmarshal(contents, &manifest); err != nil {
			return fmt.Errorf("decode ad restore manifest: %w", err)
		}
		if manifest.FormatVersion != adRestoreManifestVersion {
			return fmt.Errorf("unsupported ad restore manifest version %d", manifest.FormatVersion)
		}
		if manifest.KnownAds == nil {
			manifest.KnownAds = []model.AdImageRestoreKnown{}
		}
		if manifest.RemovedPages == nil {
			manifest.RemovedPages = []model.AdImageRemovedPage{}
		}
		if err := update(&manifest); err != nil {
			return err
		}
		manifest.UpdatedAt = time.Now().UTC()
		return writeAdRestoreManifest(manifestPath, manifest)
	})
}

func verifyAdBackupCopy(downloadRoot string, record model.AdImageRemovedPage) error {
	if strings.TrimSpace(record.CopyPath) == "" {
		return errors.New("removed page has no preserved image path")
	}
	adsRoot, err := filepath.Abs(filepath.Join(downloadRoot, "_ads"))
	if err != nil {
		return fmt.Errorf("resolve ad image directory: %w", err)
	}
	copyPath := filepath.Clean(filepath.FromSlash(record.CopyPath))
	if filepath.IsAbs(copyPath) {
		return errors.New("preserved image path must be relative to _ads")
	}
	absoluteCopyPath, err := filepath.Abs(filepath.Join(adsRoot, copyPath))
	if err != nil {
		return fmt.Errorf("resolve preserved image path: %w", err)
	}
	relativeCopyPath, err := filepath.Rel(adsRoot, absoluteCopyPath)
	if err != nil || relativeCopyPath == ".." || strings.HasPrefix(relativeCopyPath, ".."+string(filepath.Separator)) {
		return errors.New("preserved image path escapes _ads")
	}
	info, err := os.Lstat(absoluteCopyPath)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", absoluteCopyPath, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("preserved image copy is not a regular file: %s", absoluteCopyPath)
	}
	hash, err := sha256File(absoluteCopyPath)
	if err != nil {
		return fmt.Errorf("hash %s: %w", absoluteCopyPath, err)
	}
	if !strings.EqualFold(hash, record.ImageSHA256) {
		return fmt.Errorf("preserved image hash mismatch for %s", absoluteCopyPath)
	}
	return nil
}

func writeAdRestoreManifest(path string, manifest model.AdImageRestoreManifest) error {
	contents, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ad restore manifest: %w", err)
	}
	contents = append(contents, '\n')
	temporary, err := os.CreateTemp(filepath.Dir(path), ".restore-manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary ad restore manifest: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}()
	if err := temporary.Chmod(0o644); err != nil {
		return fmt.Errorf("set ad restore manifest mode: %w", err)
	}
	if _, err := temporary.Write(contents); err != nil {
		return fmt.Errorf("write ad restore manifest: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("sync ad restore manifest: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close ad restore manifest: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("publish ad restore manifest: %w", err)
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("open ad restore manifest directory: %w", err)
	}
	defer directory.Close()
	if err := directory.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return fmt.Errorf("sync ad restore manifest directory: %w", err)
	}
	return nil
}

func sha256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	checksum := sha256.New()
	if _, err := io.Copy(checksum, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(checksum.Sum(nil)), nil
}
