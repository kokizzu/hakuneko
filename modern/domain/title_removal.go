package domain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kokizzu/hakuneko-modern/model"
)

func (s *Scanner) PreviewBookmarkRemoval(ctx context.Context, connector, mangaID string) (model.Bookmark, []string, error) {
	unlock := s.titleLocks.acquire(titleOperationKey(connector, mangaID), true)
	defer unlock()
	return s.previewBookmarkRemovalLocked(ctx, connector, mangaID)
}

func (s *Scanner) previewBookmarkRemovalLocked(ctx context.Context, connector, mangaID string) (model.Bookmark, []string, error) {
	bookmark, err := s.store.GetBookmark(ctx, connector, mangaID)
	if err != nil {
		return model.Bookmark{}, nil, err
	}
	chapters, err := s.store.ListDownloadedChapters(ctx, connector, mangaID)
	if err != nil {
		return model.Bookmark{}, nil, fmt.Errorf("list downloaded chapter files: %w", err)
	}
	paths := make([]string, 0, len(chapters))
	for _, chapter := range chapters {
		if err := s.validateRemovalPath(chapter.Path); err != nil {
			return model.Bookmark{}, nil, err
		}
		absolute, err := filepath.Abs(chapter.Path)
		if err != nil {
			return model.Bookmark{}, nil, fmt.Errorf("resolve chapter path: %w", err)
		}
		paths = append(paths, filepath.Clean(absolute))
	}
	sort.Strings(paths)
	return bookmark, paths, nil
}

// RemoveBookmark removes one bookmark and its exactly previewed local files.
// The persisted deletion record is written before files are cleaned up, so an
// interrupted cleanup still cannot cause the automatic scanner to re-download it.
func (s *Scanner) RemoveBookmark(ctx context.Context, connector, mangaID string, expectedPaths []string) (model.DeletedTitle, []string, error) {
	return s.RemoveBookmarkWithReason(ctx, connector, mangaID, expectedPaths, "")
}

func (s *Scanner) RemoveBookmarkWithReason(ctx context.Context, connector, mangaID string, expectedPaths []string, reason string) (model.DeletedTitle, []string, error) {
	unlock := s.titleLocks.acquire(titleOperationKey(connector, mangaID), true)
	defer unlock()

	_, currentPaths, err := s.previewBookmarkRemovalLocked(ctx, connector, mangaID)
	if err != nil {
		return model.DeletedTitle{}, nil, err
	}
	expected, err := canonicalRemovalPaths(expectedPaths)
	if err != nil {
		return model.DeletedTitle{}, nil, err
	}
	if !samePaths(currentPaths, expected) {
		return model.DeletedTitle{}, nil, errors.New("download files changed after the removal preview; review a fresh preview before deleting")
	}
	unlockFiles := s.lockRemovalFiles(expected)
	defer unlockFiles()

	deleted, paths, err := s.store.RemoveBookmarkWithReason(ctx, connector, mangaID, reason)
	if err != nil {
		return model.DeletedTitle{}, nil, err
	}
	trackedExisting := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			absolute, absErr := filepath.Abs(path)
			if absErr != nil {
				return deleted, []string{fmt.Sprintf("could not resolve %s: %v", path, absErr)}, nil
			}
			trackedExisting = append(trackedExisting, filepath.Clean(absolute))
		} else if !errors.Is(err, os.ErrNotExist) {
			return deleted, []string{fmt.Sprintf("could not verify %s: %v", path, err)}, nil
		}
	}
	sort.Strings(trackedExisting)
	if !samePaths(currentPaths, trackedExisting) {
		return deleted, []string{"download file list changed during removal; no files were deleted"}, nil
	}

	cleanupErrors := make([]string, 0)
	for _, path := range expected {
		if err := s.validateRemovalPath(path); err != nil {
			cleanupErrors = append(cleanupErrors, err.Error())
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			cleanupErrors = append(cleanupErrors, fmt.Sprintf("delete %s: %v", path, err))
		}
	}
	return deleted, cleanupErrors, nil
}

// DetachBookmarkWithReason removes one bookmark from the active library while
// preserving its reviewed files and read history in the deletion ledger.
func (s *Scanner) DetachBookmarkWithReason(ctx context.Context, connector, mangaID string, expectedPaths []string, reason string) (model.DeletedTitle, []string, error) {
	unlock := s.titleLocks.acquire(titleOperationKey(connector, mangaID), true)
	defer unlock()

	_, currentPaths, err := s.previewBookmarkRemovalLocked(ctx, connector, mangaID)
	if err != nil {
		return model.DeletedTitle{}, nil, err
	}
	expected, err := canonicalRemovalPaths(expectedPaths)
	if err != nil {
		return model.DeletedTitle{}, nil, err
	}
	if !samePaths(currentPaths, expected) {
		return model.DeletedTitle{}, nil, errors.New("download files changed after the detach preview; review a fresh preview before detaching")
	}
	unlockFiles := s.lockRemovalFiles(expected)
	defer unlockFiles()

	deleted, paths, err := s.store.DetachBookmarkWithReason(ctx, connector, mangaID, reason, expected)
	if err != nil {
		return model.DeletedTitle{}, nil, err
	}
	preserved, err := canonicalRemovalPaths(paths)
	if err != nil {
		return deleted, nil, err
	}
	if !samePaths(expected, preserved) {
		return deleted, nil, errors.New("download file list changed during detach; the bookmark was detached and all files were preserved")
	}
	return deleted, expected, nil
}

// DeleteBookmarkDownloads removes only the files in a fresh preview but keeps
// the bookmark. Automatic scans may queue the missing chapters again later.
func (s *Scanner) DeleteBookmarkDownloads(ctx context.Context, connector, mangaID string, expectedPaths []string) (int, []string, error) {
	unlock := s.titleLocks.acquire(titleOperationKey(connector, mangaID), true)
	defer unlock()

	_, currentPaths, err := s.previewBookmarkRemovalLocked(ctx, connector, mangaID)
	if err != nil {
		return 0, nil, err
	}
	expected, err := canonicalRemovalPaths(expectedPaths)
	if err != nil {
		return 0, nil, err
	}
	if !samePaths(currentPaths, expected) {
		return 0, nil, errors.New("download files changed after the removal preview; review a fresh preview before deleting")
	}
	unlockFiles := s.lockRemovalFiles(expected)
	defer unlockFiles()

	count, err := s.store.ClearDownloadedChapters(ctx, connector, mangaID)
	if err != nil {
		return 0, nil, err
	}
	cleanupErrors := make([]string, 0)
	for _, path := range expected {
		if err := s.validateRemovalPath(path); err != nil {
			cleanupErrors = append(cleanupErrors, err.Error())
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			cleanupErrors = append(cleanupErrors, fmt.Sprintf("delete %s: %v", path, err))
		}
	}
	return count, cleanupErrors, nil
}

// DeleteDownloadedChapterFiles removes an exact selected subset of a
// bookmark's archives and persists a skipped state for those chapters.
func (s *Scanner) DeleteDownloadedChapterFiles(ctx context.Context, connector, mangaID string, expectedPaths []string, reason string) (int, []string, error) {
	unlock := s.titleLocks.acquire(titleOperationKey(connector, mangaID), true)
	defer unlock()

	_, currentPaths, err := s.previewBookmarkRemovalLocked(ctx, connector, mangaID)
	if err != nil {
		return 0, nil, err
	}
	expected, err := canonicalRemovalPaths(expectedPaths)
	if err != nil {
		return 0, nil, err
	}
	if len(expected) == 0 {
		return 0, nil, errors.New("at least one downloaded chapter file must be selected")
	}
	currentSet := make(map[string]struct{}, len(currentPaths))
	for _, path := range currentPaths {
		currentSet[path] = struct{}{}
	}
	for _, path := range expected {
		if _, found := currentSet[path]; !found {
			return 0, nil, errors.New("selected chapter files changed after review; refresh the file list before deleting")
		}
	}

	unlockFiles := s.lockRemovalFiles(expected)
	defer unlockFiles()
	for _, path := range expected {
		if err := s.validateRemovalPath(path); err != nil {
			return 0, nil, err
		}
	}
	count, err := s.store.DeleteDownloadedChapterFiles(ctx, connector, mangaID, expected, reason)
	if err != nil {
		return 0, nil, err
	}
	cleanupErrors := make([]string, 0)
	for _, path := range expected {
		if err := s.validateRemovalPath(path); err != nil {
			cleanupErrors = append(cleanupErrors, err.Error())
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			cleanupErrors = append(cleanupErrors, fmt.Sprintf("delete %s: %v", path, err))
		}
	}
	return count, cleanupErrors, nil
}

func (s *Scanner) rejectDeletedTitle(ctx context.Context, connector, mangaID string) error {
	deleted, found, err := s.store.GetDeletedTitle(ctx, connector, mangaID)
	if err != nil {
		return fmt.Errorf("check deleted-title record: %w", err)
	}
	if found {
		return &model.DeletedTitleError{Deleted: deleted}
	}
	return nil
}

func (s *Scanner) validateRemovalPath(path string) error {
	if s.downloadDir == "" {
		return errors.New("download directory is not configured; refusing to delete chapter files")
	}
	root, err := filepath.Abs(s.downloadDir)
	if err != nil {
		return fmt.Errorf("resolve download directory: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve download directory symlinks: %w", err)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve chapter path: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return fmt.Errorf("resolve chapter path symlinks for %s: %w", path, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return fmt.Errorf("inspect chapter file %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to delete non-file chapter path %s", path)
	}
	relative, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return fmt.Errorf("refusing to delete chapter path outside the configured download directory: %s", path)
	}
	return nil
}

func canonicalRemovalPaths(paths []string) ([]string, error) {
	canonical := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		absolute, err := filepath.Abs(strings.TrimSpace(path))
		if err != nil || strings.TrimSpace(path) == "" {
			return nil, errors.New("removal preview contains an invalid chapter path")
		}
		absolute = filepath.Clean(absolute)
		if _, duplicate := seen[absolute]; duplicate {
			return nil, fmt.Errorf("removal preview contains duplicate chapter path %s", absolute)
		}
		seen[absolute] = struct{}{}
		canonical = append(canonical, absolute)
	}
	sort.Strings(canonical)
	return canonical, nil
}

func samePaths(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if filepath.Clean(left[index]) != filepath.Clean(right[index]) {
			return false
		}
	}
	return true
}
