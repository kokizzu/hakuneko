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

	"github.com/kokizzu/hakuneko-modern/internal/backuppath"
	"github.com/kokizzu/hakuneko-modern/model"
)

type backupReport struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

type importReport struct {
	Backup  string                         `json:"verifiedBackup"`
	Summary model.MangaRatingImportSummary `json:"summary"`
}

func main() {
	databasePath := flag.String("database", "", "path to the HakuNeko SQLite database")
	backupPath := flag.String("backup", "", "durable rollback snapshot path")
	csvPath := flag.String("csv", "", "partial ratings CSV to import")
	backupOnly := flag.Bool("backup-only", false, "create and verify a snapshot without importing")
	checkBackupPath := flag.Bool("check-backup-path", false, "validate that the backup path is outside the home directory without writing a file")
	flag.Parse()
	if *checkBackupPath {
		if strings.TrimSpace(*backupPath) == "" {
			fmt.Fprintln(os.Stderr, "--check-backup-path requires --backup")
			os.Exit(1)
		}
		if err := backuppath.CheckUserHome(*backupPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stdout, "backup destination is outside the home directory")
		return
	}

	if err := run(*databasePath, *backupPath, *csvPath, *backupOnly); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(databasePath, backupPath, csvPath string, backupOnly bool) error {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(backupPath) == "" {
		return errors.New("both --database and --backup are required")
	}
	if err := backuppath.CheckUserHome(backupPath); err != nil {
		return err
	}
	if backupOnly {
		if csvPath != "" {
			return errors.New("--csv cannot be used with --backup-only")
		}
		bytes, err := createVerifiedBackup(databasePath, backupPath)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(backupReport{Path: backupPath, Bytes: bytes})
	}
	if strings.TrimSpace(csvPath) == "" {
		return errors.New("--csv is required for import")
	}
	if err := verifyBackup(backupPath); err != nil {
		return fmt.Errorf("rollback backup is not usable: %w", err)
	}
	if err := verifyMangaRatingSchema(databasePath); err != nil {
		return fmt.Errorf("rating schema is not deployed; refusing import: %w", err)
	}
	store, err := model.OpenExisting(databasePath)
	if err != nil {
		return err
	}
	defer store.Close()

	source, err := os.Open(csvPath)
	if err != nil {
		return fmt.Errorf("open partial ratings CSV: %w", err)
	}
	defer source.Close()
	summary, err := store.ImportMangaRatingsPartialCSV(context.Background(), source, nowUTC())
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(importReport{Backup: backupPath, Summary: summary})
}

func nowUTC() time.Time { return time.Now().UTC() }

func createVerifiedBackup(databasePath, backupPath string) (int64, error) {
	if err := backuppath.CheckUserHome(backupPath); err != nil {
		return 0, err
	}
	source, err := filepath.Abs(databasePath)
	if err != nil {
		return 0, fmt.Errorf("resolve database path: %w", err)
	}
	destination, err := filepath.Abs(backupPath)
	if err != nil {
		return 0, fmt.Errorf("resolve backup path: %w", err)
	}
	if source == destination {
		return 0, errors.New("backup path must differ from the live database path")
	}
	if _, err := os.Stat(source); err != nil {
		return 0, fmt.Errorf("live database is unavailable: %w", err)
	}
	if _, err := os.Lstat(destination); err == nil {
		return 0, fmt.Errorf("backup destination already exists: %s", destination)
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("inspect backup destination: %w", err)
	}
	directory := filepath.Dir(destination)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return 0, fmt.Errorf("create backup directory: %w", err)
	}
	temporary := fmt.Sprintf("%s.building-%d", destination, os.Getpid())
	if _, err := os.Lstat(temporary); err == nil {
		return 0, fmt.Errorf("temporary backup path already exists: %s", temporary)
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("inspect temporary backup path: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(temporary)
		}
	}()

	db, err := sql.Open("sqlite", source)
	if err != nil {
		return 0, fmt.Errorf("open live SQLite database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=30000"); err != nil {
		_ = db.Close()
		return 0, fmt.Errorf("configure live SQLite backup: %w", err)
	}
	_, backupErr := db.Exec("VACUUM INTO ?", temporary)
	closeErr := db.Close()
	if backupErr != nil {
		return 0, fmt.Errorf("snapshot live SQLite database: %w", backupErr)
	}
	if closeErr != nil {
		return 0, fmt.Errorf("close live SQLite backup connection: %w", closeErr)
	}
	if err := verifyBackup(temporary); err != nil {
		return 0, fmt.Errorf("verify SQLite snapshot: %w", err)
	}
	if err := os.Chmod(temporary, 0o600); err != nil {
		return 0, fmt.Errorf("restrict backup permissions: %w", err)
	}
	if err := os.Link(temporary, destination); err != nil {
		return 0, fmt.Errorf("publish backup without overwriting an existing file: %w", err)
	}
	if err := os.Remove(temporary); err != nil {
		return 0, fmt.Errorf("remove temporary backup link: %w", err)
	}
	cleanup = false
	info, err := os.Stat(destination)
	if err != nil {
		return 0, fmt.Errorf("stat verified backup: %w", err)
	}
	return info.Size(), nil
}

func verifyBackup(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("backup must be a nonempty regular file")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		return fmt.Errorf("run SQLite integrity check: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("SQLite integrity check returned %q", integrity)
	}
	return nil
}

func verifyMangaRatingSchema(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query("PRAGMA table_info(manga_ratings)")
	if err != nil {
		return err
	}
	defer rows.Close()
	columns := make(map[string]struct{})
	for rows.Next() {
		var ordinal, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&ordinal, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return err
		}
		columns[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, required := range []string{"rating", "rating_count", "matched_title", "mal_id", "source_url", "match_status", "catalog_sha256", "ranking_sha256", "updated_at"} {
		if _, found := columns[required]; !found {
			return fmt.Errorf("manga_ratings.%s is missing", required)
		}
	}
	return nil
}
