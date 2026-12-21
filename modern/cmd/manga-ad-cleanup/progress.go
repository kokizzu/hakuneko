package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type cleanupProgress struct {
	db *sql.DB
}

func openCleanupProgress(path string, plan cleanupPlan) (*cleanupProgress, error) {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(plan.Root) == "" || strings.TrimSpace(plan.InventorySHA256) == "" || plan.GeneratedAt.IsZero() {
		return nil, errors.New("cleanup progress needs a path and complete plan identity")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	closeOnError := func(err error) (*cleanupProgress, error) {
		_ = db.Close()
		return nil, err
	}
	for _, statement := range []string{
		"PRAGMA busy_timeout=10000",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=FULL",
		"PRAGMA wal_autocheckpoint=1000",
		`CREATE TABLE IF NOT EXISTS cleanup_progress_meta (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			root TEXT NOT NULL,
			inventory_sha256 TEXT NOT NULL,
			generated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS cleanup_progress (
			archive_path TEXT PRIMARY KEY,
			state TEXT NOT NULL CHECK (state IN ('staged', 'applied')),
			after_archive_sha256 TEXT NOT NULL,
			after_archive_bytes INTEGER NOT NULL CHECK (after_archive_bytes > 0),
			staged_path TEXT NOT NULL,
			updated_at TEXT NOT NULL
		) WITHOUT ROWID`,
	} {
		if _, err := db.Exec(statement); err != nil {
			return closeOnError(fmt.Errorf("initialize cleanup progress: %w", err))
		}
	}

	identity := []any{plan.Root, plan.InventorySHA256, plan.GeneratedAt.UTC().Format(time.RFC3339Nano)}
	_, err = db.Exec(`INSERT OR IGNORE INTO cleanup_progress_meta (id, root, inventory_sha256, generated_at)
		VALUES (1, ?, ?, ?)`, identity...)
	if err != nil {
		return closeOnError(fmt.Errorf("write cleanup progress identity: %w", err))
	}
	var root, inventoryHash, generatedAt string
	if err := db.QueryRow(`SELECT root, inventory_sha256, generated_at FROM cleanup_progress_meta WHERE id = 1`).Scan(&root, &inventoryHash, &generatedAt); err != nil {
		return closeOnError(fmt.Errorf("read cleanup progress identity: %w", err))
	}
	if root != plan.Root || inventoryHash != plan.InventorySHA256 || generatedAt != plan.GeneratedAt.UTC().Format(time.RFC3339Nano) {
		return closeOnError(errors.New("cleanup progress database belongs to a different plan"))
	}
	return &cleanupProgress{db: db}, nil
}

func (progress *cleanupProgress) close() error {
	if progress == nil || progress.db == nil {
		return nil
	}
	return progress.db.Close()
}

func (progress *cleanupProgress) put(item archivePlanItem) error {
	if progress == nil || progress.db == nil {
		return errors.New("cleanup progress database is not open")
	}
	if item.ArchivePath == "" || (item.State != "staged" && item.State != "applied") || len(item.AfterArchiveSHA256) != 64 || item.AfterArchiveBytes <= 0 {
		return errors.New("cleanup progress item is incomplete")
	}
	if item.State == "staged" && item.StagedPath == "" {
		return errors.New("staged cleanup progress has no staged archive path")
	}
	_, err := progress.db.Exec(`INSERT INTO cleanup_progress
		(archive_path, state, after_archive_sha256, after_archive_bytes, staged_path, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(archive_path) DO UPDATE SET
			state = excluded.state,
			after_archive_sha256 = excluded.after_archive_sha256,
			after_archive_bytes = excluded.after_archive_bytes,
			staged_path = excluded.staged_path,
			updated_at = excluded.updated_at`,
		item.ArchivePath, item.State, item.AfterArchiveSHA256, item.AfterArchiveBytes, item.StagedPath, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("save cleanup progress for %s: %w", item.ArchivePath, err)
	}
	return nil
}

func (progress *cleanupProgress) loadPlan(plan *cleanupPlan) error {
	if progress == nil || progress.db == nil || plan == nil {
		return errors.New("cleanup progress database and plan are required")
	}
	itemsByPath := make(map[string]*archivePlanItem, len(plan.Items))
	for index := range plan.Items {
		itemsByPath[plan.Items[index].ArchivePath] = &plan.Items[index]
	}
	rows, err := progress.db.Query(`SELECT archive_path, state, after_archive_sha256, after_archive_bytes, staged_path FROM cleanup_progress`)
	if err != nil {
		return fmt.Errorf("read cleanup progress: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var archivePath, state, afterHash, stagedPath string
		var afterBytes int64
		if err := rows.Scan(&archivePath, &state, &afterHash, &afterBytes, &stagedPath); err != nil {
			return fmt.Errorf("scan cleanup progress: %w", err)
		}
		item, found := itemsByPath[archivePath]
		if !found {
			return fmt.Errorf("cleanup progress archive is absent from the reviewed plan: %s", archivePath)
		}
		if state != "staged" && state != "applied" {
			return fmt.Errorf("cleanup progress for %s has invalid state %q", archivePath, state)
		}
		if item.AfterArchiveSHA256 != "" && item.AfterArchiveSHA256 != afterHash {
			return fmt.Errorf("cleanup progress hash differs from plan for %s", archivePath)
		}
		if item.AfterArchiveBytes > 0 && item.AfterArchiveBytes != afterBytes {
			return fmt.Errorf("cleanup progress size differs from plan for %s", archivePath)
		}
		item.State = state
		item.AfterArchiveSHA256 = afterHash
		item.AfterArchiveBytes = afterBytes
		item.StagedPath = stagedPath
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate cleanup progress: %w", err)
	}
	return nil
}
