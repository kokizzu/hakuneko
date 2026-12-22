package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/internal/backuppath"
	"github.com/kokizzu/hakuneko-modern/model"
	_ "modernc.org/sqlite"
)

type refreshReport struct {
	Bookmarks               int            `json:"bookmarks"`
	Stale                   int            `json:"staleBefore"`
	MetadataRefreshNeeded   int            `json:"metadataRefreshNeeded"`
	MetadataRowsToNormalize int            `json:"metadataRowsToNormalize"`
	QueueRowsToNormalize    int            `json:"queueRowsToNormalize"`
	ProgressRowsToNormalize int            `json:"progressRowsToNormalize"`
	PathConflicts           int            `json:"distinctPathConflicts"`
	Updated                 int            `json:"updated"`
	Skipped                 int            `json:"alreadyCurrent"`
	Failed                  int            `json:"failed"`
	Backup                  string         `json:"backup,omitempty"`
	Errors                  []refreshError `json:"errors,omitempty"`
}

type refreshError struct {
	Title string `json:"title"`
	ID    string `json:"mangaId"`
	Error string `json:"error"`
}

type repairPlan struct {
	bookmark  model.Bookmark
	refresh   bool
	normalize bool
	chapterID string
	language  string
}

func main() {
	apply := flag.Bool("apply", false, "refresh existing nHentai bookmark titles and cached chapter labels")
	flag.Parse()
	if err := run(*apply); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(apply bool) error {
	cfg, err := conf.Load()
	if err != nil {
		return err
	}
	store, err := model.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer store.Close()

	ctx := context.Background()
	bookmarks, err := listNHentaiBookmarks(ctx, store)
	if err != nil {
		return err
	}
	report := refreshReport{Bookmarks: len(bookmarks), Errors: make([]refreshError, 0)}
	plans := make([]repairPlan, 0, len(bookmarks))
	for _, bookmark := range bookmarks {
		chapters, listErr := store.ListCachedChapters(ctx, bookmark.Connector, bookmark.MangaID)
		if listErr != nil {
			return fmt.Errorf("inspect cached chapters for %s (%s): %w", bookmark.Title, bookmark.MangaID, listErr)
		}
		plan := repairPlan{bookmark: bookmark, refresh: bookmarkNeedsRefresh(bookmark, chapters)}
		if !plan.refresh {
			plan.chapterID, plan.language = chapters[0].ID, chapters[0].Language
			titleKey := domain.ChapterTitleKey("Oneshot", plan.language)
			state, auditErr := store.AuditNHentaiOneShotMetadata(ctx, bookmark.MangaID, plan.chapterID, titleKey)
			if auditErr != nil {
				return fmt.Errorf("inspect local nHentai metadata for %s (%s): %w", bookmark.Title, bookmark.MangaID, auditErr)
			}
			plan.normalize = state.NeedsNormalization()
			report.MetadataRowsToNormalize += state.StaleDownloadedRows
			report.QueueRowsToNormalize += state.StaleQueueRows
			if state.ReadingProgressStale {
				report.ProgressRowsToNormalize++
			}
			if state.DistinctDownloadPaths > 1 {
				report.PathConflicts++
			}
		}
		if plan.refresh || plan.normalize {
			plans = append(plans, plan)
		}
	}
	report.MetadataRefreshNeeded = countRefreshPlans(plans)
	report.Stale = len(plans)
	report.Skipped = countAlreadyCurrent(report.Bookmarks, report.Stale)
	if !apply || report.Stale == 0 {
		return json.NewEncoder(os.Stdout).Encode(report)
	}

	backup, err := backupDatabase(ctx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("create rollback backup before refreshing metadata: %w", err)
	}
	report.Backup = backup
	scanner := domain.NewScanner(store, cfg.DownloadDir, cfg.UseSubdirectory, cfg.ChapterFormat)
	for index, plan := range plans {
		bookmark := plan.bookmark
		chapterID, language := plan.chapterID, plan.language
		var repairErr error
		if plan.refresh {
			requestCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			chapters, refreshErr := scanner.ListMangaChapters(requestCtx, bookmark)
			cancel()
			if refreshErr == nil {
				refreshErr = validateRefreshResult(chapters)
			}
			if refreshErr == nil {
				saved, verifyErr := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
				cached, cacheErr := store.ListCachedChapters(ctx, bookmark.Connector, bookmark.MangaID)
				if verifyErr != nil {
					refreshErr = verifyErr
				} else if cacheErr != nil {
					refreshErr = cacheErr
				} else if saved.Title != chapters[0].MangaTitle || len(cached) != 1 || cached[0].Title != "Oneshot" {
					refreshErr = errors.New("database did not persist the proper gallery title and Oneshot chapter")
				} else {
					chapterID, language = cached[0].ID, cached[0].Language
				}
			}
			repairErr = refreshErr
		}
		if repairErr == nil {
			titleKey := domain.ChapterTitleKey("Oneshot", language)
			repairErr = store.NormalizeNHentaiOneShotMetadata(ctx, bookmark.MangaID, chapterID, titleKey)
		}
		if repairErr != nil {
			report.Failed++
			report.Errors = append(report.Errors, refreshError{Title: bookmark.Title, ID: bookmark.MangaID, Error: repairErr.Error()})
		} else {
			report.Updated++
		}
		if (index+1)%20 == 0 || index+1 == len(plans) {
			fmt.Fprintf(os.Stderr, "nHentai metadata repaired: %d/%d (%d failed)\n", index+1, len(plans), report.Failed)
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if report.Failed > 0 {
		return fmt.Errorf("%d of %d stale nHentai bookmarks could not be refreshed; rollback copy is %s", report.Failed, report.Stale, report.Backup)
	}
	return nil
}

func countRefreshPlans(plans []repairPlan) int {
	count := 0
	for _, plan := range plans {
		if plan.refresh {
			count++
		}
	}
	return count
}

func countAlreadyCurrent(bookmarks, stale int) int {
	current := bookmarks - stale
	if current < 0 {
		return 0
	}
	return current
}

func listNHentaiBookmarks(ctx context.Context, store *model.Store) ([]model.Bookmark, error) {
	const pageSize = 500
	bookmarks := make([]model.Bookmark, 0)
	for offset := 0; ; offset += pageSize {
		page, total, err := store.ListBookmarks(ctx, "", "nhentai", pageSize, offset)
		if err != nil {
			return nil, err
		}
		bookmarks = append(bookmarks, page...)
		if offset+len(page) >= total || len(page) == 0 {
			return bookmarks, nil
		}
	}
}

func bookmarkNeedsRefresh(bookmark model.Bookmark, chapters []model.CachedChapter) bool {
	if isPlaceholderTitle(bookmark.Title) || len(chapters) != 1 {
		return true
	}
	return chapters[0].Title != "Oneshot"
}

func isPlaceholderTitle(title string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), "nhentai gallery ")
}

func backupDatabase(ctx context.Context, source string) (string, error) {
	if err := backuppath.CheckUserHome(filepath.Join(os.TempDir(), "hakuneko-nhentai-refresh", "library.sqlite")); err != nil {
		return "", err
	}
	directory, err := os.MkdirTemp("", "hakuneko-nhentai-refresh-")
	if err != nil {
		return "", err
	}
	backup := filepath.Join(directory, "library.sqlite")
	db, err := sql.Open("sqlite", source)
	if err == nil {
		db.SetMaxOpenConns(1)
		_, err = db.ExecContext(ctx, "VACUUM INTO ?", backup)
		closeErr := db.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		_ = os.RemoveAll(directory)
		return "", err
	}
	if _, err := os.Stat(backup); err != nil {
		_ = os.RemoveAll(directory)
		return "", fmt.Errorf("SQLite backup did not produce a file: %w", err)
	}
	return backup, nil
}

func validateRefreshResult(chapters []domain.Chapter) error {
	if len(chapters) != 1 || chapters[0].Title != "Oneshot" || isPlaceholderTitle(chapters[0].MangaTitle) {
		return errors.New("source did not return a proper gallery title and the Oneshot chapter")
	}
	return nil
}
