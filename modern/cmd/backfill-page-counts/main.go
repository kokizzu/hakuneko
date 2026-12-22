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

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/internal/backuppath"
	"github.com/kokizzu/hakuneko-modern/model"
)

type backfillReport struct {
	Files                int             `json:"files"`
	PageCountsAlreadySet int             `json:"pageCountsAlreadySet"`
	PageCountsMissing    int             `json:"pageCountsMissing"`
	PageCountsRepairable int             `json:"pageCountsRepairable"`
	TotalPages           int64           `json:"totalPages"`
	Updated              int             `json:"updated"`
	MissingFiles         int             `json:"missingFiles"`
	Failed               int             `json:"failed"`
	Backup               string          `json:"backup,omitempty"`
	Errors               []backfillError `json:"errors,omitempty"`
}

type backfillError struct {
	Connector string `json:"connector"`
	MangaID   string `json:"mangaId"`
	Title     string `json:"title"`
	Path      string `json:"path"`
	Error     string `json:"error"`
}

func main() {
	apply := flag.Bool("apply", false, "count and store pages for downloaded chapters")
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
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		return err
	}
	report := inspectBackfill(files)
	if !apply {
		report = inspectPageCountBackfill(files, domain.CountCBZPages)
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if report.PageCountsMissing == 0 {
		return json.NewEncoder(os.Stdout).Encode(report)
	}

	backup, err := backupDatabase(ctx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("create rollback backup before backfilling chapter pages: %w", err)
	}
	report = applyPageCountBackfill(ctx, store, files, domain.CountCBZPages)
	report.Backup = backup
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if report.Failed > 0 || report.MissingFiles > 0 {
		return fmt.Errorf("page counts updated for %d of %d missing chapters; %d missing files and %d unreadable chapters; rollback copy is %s", report.Updated, report.PageCountsMissing, report.MissingFiles, report.Failed, report.Backup)
	}
	return nil
}

func inspectBackfill(files []model.DownloadedChapterFile) backfillReport {
	report := backfillReport{Files: len(files), Errors: make([]backfillError, 0)}
	for _, file := range files {
		if file.PageCount > 0 {
			report.PageCountsAlreadySet++
			report.TotalPages += int64(file.PageCount)
		} else {
			report.PageCountsMissing++
		}
	}
	return report
}

func inspectPageCountBackfill(files []model.DownloadedChapterFile, countPages func(string) (int, error)) backfillReport {
	report := inspectBackfill(files)
	for _, file := range files {
		if file.PageCount > 0 {
			continue
		}
		pageCount, err := countPages(file.Path)
		if err == nil && pageCount == 0 {
			err = errors.New("chapter contains no image pages")
		}
		if err != nil {
			if os.IsNotExist(err) {
				report.MissingFiles++
			} else {
				report.Failed++
			}
			report.Errors = append(report.Errors, backfillError{
				Connector: file.Connector, MangaID: file.MangaID, Title: file.Title,
				Path: file.Path, Error: err.Error(),
			})
			continue
		}
		report.PageCountsRepairable++
		report.TotalPages += int64(pageCount)
	}
	return report
}

func applyPageCountBackfill(ctx context.Context, store *model.Store, files []model.DownloadedChapterFile, countPages func(string) (int, error)) backfillReport {
	report := inspectBackfill(files)
	countsByPath := make(map[string]int)
	failedPaths := make(map[string]error)
	for index, file := range files {
		if file.PageCount > 0 {
			continue
		}
		pageCount, found := countsByPath[file.Path]
		countErr := failedPaths[file.Path]
		if !found && countErr == nil {
			pageCount, countErr = countPages(file.Path)
			if countErr == nil && pageCount == 0 {
				countErr = errors.New("chapter contains no image pages")
			}
			if countErr == nil {
				countsByPath[file.Path] = pageCount
			} else {
				failedPaths[file.Path] = countErr
			}
		}
		if countErr != nil {
			if os.IsNotExist(countErr) {
				report.MissingFiles++
			} else {
				report.Failed++
			}
			report.Errors = append(report.Errors, backfillError{
				Connector: file.Connector, MangaID: file.MangaID, Title: file.Title,
				Path: file.Path, Error: countErr.Error(),
			})
			continue
		}
		if err := store.UpdateDownloadedChapterPageCount(ctx, file.Connector, file.MangaID, file.TitleKey, pageCount); err != nil {
			report.Failed++
			report.Errors = append(report.Errors, backfillError{Connector: file.Connector, MangaID: file.MangaID, Title: file.Title, Path: file.Path, Error: err.Error()})
			continue
		}
		report.Updated++
		report.TotalPages += int64(pageCount)
		if (index+1)%500 == 0 || index+1 == len(files) {
			fmt.Fprintf(os.Stderr, "chapter page counts backfilled: %d/%d (%d failed)\n", report.PageCountsAlreadySet+report.Updated+report.Failed+report.MissingFiles, len(files), report.Failed)
		}
	}
	return report
}

func backupDatabase(ctx context.Context, source string) (string, error) {
	if err := backuppath.CheckUserHome(filepath.Join(os.TempDir(), "hakuneko-page-counts", "library.sqlite")); err != nil {
		return "", err
	}
	directory, err := os.MkdirTemp("", "hakuneko-page-counts-")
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
