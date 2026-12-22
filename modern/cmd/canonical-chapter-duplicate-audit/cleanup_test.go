package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupPlanRepointsDuplicateWithoutChangingReadingState(t *testing.T) {
	databasePath, root, primaryPath, duplicatePath := newCleanupFixture(t)
	insertAuditDownload(t, databasePath, "primary", "primary-id", "Chapter 1", primaryPath)
	insertAuditDownload(t, databasePath, "mangadot", "alternate-id", "Chapter 1", duplicatePath)
	if _, err := os.Stat(duplicatePath); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO chapters VALUES('mangadot','alternate-id','episode-1','Episode 1','en','downloaded',?,'',11);
INSERT INTO reading_progress VALUES('mangadot','alternate-id','episode-1','chapter 1 lang en','Episode 1','started',7,12);
INSERT INTO chapter_read_states VALUES('mangadot','alternate-id','chapter 1 lang en','episode-1','Episode 1',13);`, duplicatePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reportPath := filepath.Join(t.TempDir(), "audit.json")
	audited, err := buildReport(context.Background(), databasePath, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeReport(reportPath, audited); err != nil {
		t.Fatal(err)
	}
	plan, err := buildCleanupPlan(context.Background(), databasePath, root, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.ReadyFiles != 1 || plan.Summary.BlockedFiles != 0 || plan.Summary.DownloadRows != 1 || plan.Summary.ChapterRows != 1 {
		t.Fatalf("cleanup plan summary = %+v; want one safe file and one reference in each table", plan.Summary)
	}
	planPath := filepath.Join(t.TempDir(), "cleanup-plan.json")
	if err := writeJSONExclusive(planPath, plan); err != nil {
		t.Fatal(err)
	}
	result, err := applyCleanupPlan(context.Background(), databasePath, root, planPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.FilesRemoved != 1 || result.DatabaseRowsUpdated != 1 || result.ChapterRowsUpdated != 1 {
		t.Fatalf("apply summary = %+v; want one file and both path references updated", result)
	}
	if _, err := os.Stat(duplicatePath); !os.IsNotExist(err) {
		t.Fatalf("duplicate archive still exists or has unexpected error: %v", err)
	}
	if _, err := os.Stat(primaryPath); err != nil {
		t.Fatalf("primary archive was changed: %v", err)
	}
	db, err = sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var downloadedPath, chapterPath, status, progressTitle, readTitle string
	var pageNumber int
	if err := db.QueryRow(`SELECT download_path FROM downloaded_chapters WHERE connector='mangadot' AND manga_id='alternate-id'`).Scan(&downloadedPath); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT download_path FROM chapters WHERE connector='mangadot' AND manga_id='alternate-id' AND chapter_id='episode-1'`).Scan(&chapterPath); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT status,page_number,chapter_title FROM reading_progress WHERE connector='mangadot' AND manga_id='alternate-id'`).Scan(&status, &pageNumber, &progressTitle); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT chapter_title FROM chapter_read_states WHERE connector='mangadot' AND manga_id='alternate-id'`).Scan(&readTitle); err != nil {
		t.Fatal(err)
	}
	if downloadedPath != primaryPath || chapterPath != primaryPath {
		t.Fatalf("mappings = downloaded %q / chapter %q; want keeper %q", downloadedPath, chapterPath, primaryPath)
	}
	if status != "started" || pageNumber != 7 || progressTitle != "Episode 1" || readTitle != "Episode 1" {
		t.Fatalf("reading state changed: status=%q page=%d progressTitle=%q readTitle=%q", status, pageNumber, progressTitle, readTitle)
	}
	verified, err := verifyCleanupPlan(context.Background(), databasePath, root, planPath)
	if err != nil {
		t.Fatal(err)
	}
	if verified.VerifiedFiles != 1 || verified.DownloadRows != 1 || verified.ChapterRows != 1 {
		t.Fatalf("verify summary = %+v; want one verified file and both mappings", verified)
	}
}

func TestCleanupPlanPreservesFileSharedWithDifferentChapter(t *testing.T) {
	databasePath, root, primaryPath, duplicatePath := newCleanupFixture(t)
	insertAuditDownload(t, databasePath, "primary", "primary-id", "Chapter 1", primaryPath)
	insertAuditDownload(t, databasePath, "mangadot", "alternate-id", "Chapter 1", duplicatePath)
	insertAuditDownload(t, databasePath, "mangadot", "alternate-id", "Chapter 2", duplicatePath)
	reportPath := filepath.Join(t.TempDir(), "audit.json")
	audited, err := buildReport(context.Background(), databasePath, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeReport(reportPath, audited); err != nil {
		t.Fatal(err)
	}
	plan, err := buildCleanupPlan(context.Background(), databasePath, root, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.ReadyFiles != 0 || plan.Summary.BlockedFiles != 1 || len(plan.Items) != 1 || plan.Items[0].Status != "blocked" {
		t.Fatalf("unsafe shared path was not blocked: summary=%+v items=%+v", plan.Summary, plan.Items)
	}
	if _, err := os.Stat(duplicatePath); err != nil {
		t.Fatalf("blocked duplicate was changed: %v", err)
	}
}

func TestApplyCleanupPlanRejectsChangedArchiveBeforeDatabaseUpdate(t *testing.T) {
	databasePath, root, primaryPath, duplicatePath := newCleanupFixture(t)
	insertAuditDownload(t, databasePath, "primary", "primary-id", "Chapter 1", primaryPath)
	insertAuditDownload(t, databasePath, "mangadot", "alternate-id", "Chapter 1", duplicatePath)
	reportPath := filepath.Join(t.TempDir(), "audit.json")
	audited, err := buildReport(context.Background(), databasePath, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeReport(reportPath, audited); err != nil {
		t.Fatal(err)
	}
	plan, err := buildCleanupPlan(context.Background(), databasePath, root, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(t.TempDir(), "cleanup-plan.json")
	if err := writeJSONExclusive(planPath, plan); err != nil {
		t.Fatal(err)
	}
	writeAuditArchive(t, duplicatePath, []byte("changed page bytes"))
	if _, err := applyCleanupPlan(context.Background(), databasePath, root, planPath); err == nil {
		t.Fatal("apply accepted an archive changed after the reviewed plan")
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var mappedPath string
	if err := db.QueryRow(`SELECT download_path FROM downloaded_chapters WHERE connector='mangadot' AND manga_id='alternate-id'`).Scan(&mappedPath); err != nil {
		t.Fatal(err)
	}
	if mappedPath != duplicatePath {
		t.Fatalf("changed archive mapping was updated to %q; want original %q", mappedPath, duplicatePath)
	}
}

func newCleanupFixture(t *testing.T) (databasePath, root, primaryPath, duplicatePath string) {
	t.Helper()
	root = t.TempDir()
	databasePath = filepath.Join(t.TempDir(), "library.sqlite")
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE canonical_titles(title_id TEXT PRIMARY KEY,title TEXT,primary_connector TEXT,primary_manga_id TEXT);
CREATE TABLE canonical_title_sources(title_id TEXT,connector TEXT,connector_name TEXT,manga_id TEXT);
CREATE TABLE bookmarks(connector TEXT,manga_id TEXT);
CREATE TABLE downloaded_chapters(connector TEXT,manga_id TEXT,title_key TEXT,title TEXT,download_path TEXT,page_count INTEGER,file_size_bytes INTEGER,downloaded_at INTEGER);
CREATE TABLE chapters(connector TEXT,manga_id TEXT,chapter_id TEXT,title TEXT,language TEXT,state TEXT,download_path TEXT,error TEXT,updated_at INTEGER);
CREATE TABLE reading_progress(connector TEXT,manga_id TEXT,chapter_id TEXT,title_key TEXT,chapter_title TEXT,status TEXT,page_number INTEGER,updated_at INTEGER);
CREATE TABLE chapter_read_states(connector TEXT,manga_id TEXT,title_key TEXT,chapter_id TEXT,chapter_title TEXT,read_at INTEGER);
INSERT INTO canonical_titles VALUES('title-1','Shared Manga','primary','primary-id');
INSERT INTO canonical_title_sources VALUES('title-1','primary','Primary','primary-id');
INSERT INTO canonical_title_sources VALUES('title-1','mangadot','MangaDot','alternate-id');
INSERT INTO bookmarks VALUES('primary','primary-id');
INSERT INTO bookmarks VALUES('mangadot','alternate-id');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	primaryPath = filepath.Join(root, "primary.cbz")
	duplicatePath = filepath.Join(root, "duplicate.cbz")
	writeAuditArchive(t, primaryPath, []byte("page 1"), []byte("page 2"))
	writeAuditArchive(t, duplicatePath, []byte("page 1"), []byte("page 2"))
	return databasePath, root, primaryPath, duplicatePath
}
