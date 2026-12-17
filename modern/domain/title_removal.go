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
	skippedChapters, err := s.chapterSkipsForDownloadedFiles(ctx, connector, mangaID, expected)
	if err != nil {
		return 0, nil, err
	}
	count, err := s.store.DeleteDownloadedChapterFiles(ctx, connector, mangaID, expected, reason, skippedChapters)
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

func (s *Scanner) chapterSkipsForDownloadedFiles(ctx context.Context, connector, mangaID string, paths []string) ([]model.DownloadedChapterSkip, error) {
	downloaded, err := s.store.ListDownloadedChapters(ctx, connector, mangaID)
	if err != nil {
		return nil, fmt.Errorf("match selected files to downloaded chapters: %w", err)
	}
	downloadedByPath := make(map[string][]model.DownloadedChapter, len(downloaded))
	for _, chapter := range downloaded {
		absolute, err := filepath.Abs(chapter.Path)
		if err != nil {
			return nil, fmt.Errorf("resolve downloaded chapter path: %w", err)
		}
		path := filepath.Clean(absolute)
		downloadedByPath[path] = append(downloadedByPath[path], chapter)
	}
	cached, err := s.store.ListCachedChapters(ctx, connector, mangaID)
	if err != nil {
		return nil, fmt.Errorf("read cached source chapters for deletion: %w", err)
	}
	cachedByTitleKey := make(map[string][]model.CachedChapter, len(cached))
	for _, chapter := range cached {
		titleKey := ChapterTitleKey(chapter.Title, chapter.Language)
		if titleKey != "" {
			cachedByTitleKey[titleKey] = append(cachedByTitleKey[titleKey], chapter)
		}
	}
	skippedByIdentity := make(map[string]model.DownloadedChapterSkip)
	for _, selectedPath := range paths {
		path := filepath.Clean(selectedPath)
		archives := downloadedByPath[path]
		if len(archives) == 0 {
			return nil, fmt.Errorf("selected chapter file %q has no downloaded chapter metadata", filepath.Base(path))
		}
		for _, archive := range archives {
			chapters := cachedByTitleKey[archive.TitleKey]
			if len(chapters) == 0 {
				return nil, fmt.Errorf("source chapter for %q is not cached; refresh its chapter list before deleting it", filepath.Base(path))
			}
			for _, chapter := range chapters {
				state, _, found, err := s.store.ChapterState(ctx, connector, mangaID, chapter.ID, chapter.Language)
				if err != nil {
					return nil, fmt.Errorf("check selected chapter state: %w", err)
				}
				if found && state == "downloading" {
					return nil, fmt.Errorf("selected chapter %q currently has an active download", chapter.Title)
				}
				identity := chapter.ID + "\x00" + chapter.Language + "\x00" + archive.TitleKey
				skippedByIdentity[identity] = model.DownloadedChapterSkip{
					ID: chapter.ID, Title: chapter.Title, Language: chapter.Language, TitleKey: archive.TitleKey,
				}
			}
		}
	}
	skipped := make([]model.DownloadedChapterSkip, 0, len(skippedByIdentity))
	for _, chapter := range skippedByIdentity {
		skipped = append(skipped, chapter)
	}
	return skipped, nil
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
