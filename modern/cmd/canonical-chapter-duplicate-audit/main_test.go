package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	_ "modernc.org/sqlite"
)

func TestBuildReportFindsOnlyExactCrossSourcePageDuplicates(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
CREATE TABLE canonical_titles(title_id TEXT PRIMARY KEY,title TEXT,primary_connector TEXT,primary_manga_id TEXT);
CREATE TABLE canonical_title_sources(title_id TEXT,connector TEXT,connector_name TEXT,manga_id TEXT);
CREATE TABLE bookmarks(connector TEXT,manga_id TEXT);
CREATE TABLE downloaded_chapters(connector TEXT,manga_id TEXT,title_key TEXT,title TEXT,download_path TEXT,page_count INTEGER,file_size_bytes INTEGER,downloaded_at INTEGER);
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

	primaryExact := filepath.Join(root, "primary-chapter-1.cbz")
	alternateExact := filepath.Join(root, "alternate-chapter-1.cbz")
	primaryOther := filepath.Join(root, "primary-chapter-2.cbz")
	alternateOther := filepath.Join(root, "alternate-chapter-2.cbz")
	writeAuditArchive(t, primaryExact, []byte("page 1"), []byte("page 2"))
	writeAuditArchive(t, alternateExact, []byte("page 1"), []byte("page 2"))
	writeAuditArchive(t, primaryOther, []byte("primary edition"))
	writeAuditArchive(t, alternateOther, []byte("alternate edition"))
	insertAuditDownload(t, databasePath, "primary", "primary-id", "Chapter 1", primaryExact)
	insertAuditDownload(t, databasePath, "mangadot", "alternate-id", "Episode 1", alternateExact)
	insertAuditDownload(t, databasePath, "primary", "primary-id", "Chapter 2", primaryOther)
	insertAuditDownload(t, databasePath, "mangadot", "alternate-id", "Episode 2", alternateOther)

	result, err := buildReport(context.Background(), databasePath, root)
	if err != nil {
		t.Fatal(err)
	}
	if result.TrackedFiles != 4 || result.CandidatePairs != 2 || result.ExactPageSequence != 1 || result.DifferentPageContent != 1 {
		t.Fatalf("audit counts = tracked %d, candidates %d, exact %d, different %d; want 4, 2, 1, 1", result.TrackedFiles, result.CandidatePairs, result.ExactPageSequence, result.DifferentPageContent)
	}
	var exactPair *pair
	for index := range result.Pairs {
		if result.Pairs[index].SamePageSequence {
			exactPair = &result.Pairs[index]
		}
	}
	if exactPair == nil || exactPair.Left.Connector != "mangadot" || exactPair.Right.Connector != "primary" {
		t.Fatalf("exact pair = %+v; want both connector names and exact content", exactPair)
	}
	if exactPair.Left.Primary || !exactPair.Right.Primary {
		t.Fatalf("primary source flags = left %t/right %t; want primary only on canonical source", exactPair.Left.Primary, exactPair.Right.Primary)
	}
}

func TestBuildReportDoesNotCompareDifferentTitlesOrLanguages(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE canonical_titles(title_id TEXT PRIMARY KEY,title TEXT,primary_connector TEXT,primary_manga_id TEXT);
CREATE TABLE canonical_title_sources(title_id TEXT,connector TEXT,connector_name TEXT,manga_id TEXT);
CREATE TABLE bookmarks(connector TEXT,manga_id TEXT);
CREATE TABLE downloaded_chapters(connector TEXT,manga_id TEXT,title_key TEXT,title TEXT,download_path TEXT,page_count INTEGER,file_size_bytes INTEGER,downloaded_at INTEGER);
INSERT INTO canonical_titles VALUES('title-1','Shared Manga','primary','primary-id');
INSERT INTO canonical_titles VALUES('title-2','Different Manga','third','third-id');
INSERT INTO canonical_title_sources VALUES('title-1','primary','Primary','primary-id');
INSERT INTO canonical_title_sources VALUES('title-1','alternate','Alternate','alternate-id');
INSERT INTO canonical_title_sources VALUES('title-2','third','Third','third-id');
INSERT INTO canonical_title_sources VALUES('title-2','fourth','Fourth','fourth-id');
INSERT INTO bookmarks VALUES('primary','primary-id');
INSERT INTO bookmarks VALUES('alternate','alternate-id');
INSERT INTO bookmarks VALUES('third','third-id');
INSERT INTO bookmarks VALUES('fourth','fourth-id');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(root, "first.cbz")
	second := filepath.Join(root, "second.cbz")
	third := filepath.Join(root, "third.cbz")
	fourth := filepath.Join(root, "fourth.cbz")
	writeAuditArchive(t, first, []byte("same pages"))
	writeAuditArchive(t, second, []byte("same pages"))
	writeAuditArchive(t, third, []byte("same pages"))
	writeAuditArchive(t, fourth, []byte("same pages"))
	insertAuditDownload(t, databasePath, "primary", "primary-id", "Chapter 1", first)
	insertAuditDownload(t, databasePath, "alternate", "alternate-id", "Chapter 2", second)
	insertAuditDownload(t, databasePath, "third", "third-id", "Chapter 1", third)
	insertAuditDownloadLanguage(t, databasePath, "fourth", "fourth-id", "Chapter 1", "id", fourth)

	result, err := buildReport(context.Background(), databasePath, root)
	if err != nil {
		t.Fatal(err)
	}
	if result.CandidatePairs != 0 || result.ExactPageSequence != 0 || len(result.Pairs) != 0 {
		t.Fatalf("audit compared unrelated titles/languages: %+v", result)
	}
}

func TestBuildReportForTitleScopesArchiveComparison(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE canonical_titles(title_id TEXT PRIMARY KEY,title TEXT,primary_connector TEXT,primary_manga_id TEXT);
CREATE TABLE canonical_title_sources(title_id TEXT,connector TEXT,connector_name TEXT,manga_id TEXT);
CREATE TABLE bookmarks(connector TEXT,manga_id TEXT);
CREATE TABLE downloaded_chapters(connector TEXT,manga_id TEXT,title_key TEXT,title TEXT,download_path TEXT,page_count INTEGER,file_size_bytes INTEGER,downloaded_at INTEGER);
INSERT INTO canonical_titles VALUES('target','Target Manga','primary','target-primary');
INSERT INTO canonical_titles VALUES('other','Other Manga','other-primary','other-primary-id');
INSERT INTO canonical_title_sources VALUES('target','primary','Primary','target-primary');
INSERT INTO canonical_title_sources VALUES('target','alternate','Alternate','target-alternate');
INSERT INTO canonical_title_sources VALUES('other','other-primary','Other Primary','other-primary-id');
INSERT INTO canonical_title_sources VALUES('other','other-alternate','Other Alternate','other-alternate-id');
INSERT INTO bookmarks VALUES('primary','target-primary');
INSERT INTO bookmarks VALUES('alternate','target-alternate');
INSERT INTO bookmarks VALUES('other-primary','other-primary-id');
INSERT INTO bookmarks VALUES('other-alternate','other-alternate-id');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	paths := []string{
		filepath.Join(root, "target-primary.cbz"),
		filepath.Join(root, "target-alternate.cbz"),
		filepath.Join(root, "other-primary.cbz"),
		filepath.Join(root, "other-alternate.cbz"),
	}
	for _, path := range paths {
		writeAuditArchive(t, path, []byte("same chapter pages"))
	}
	insertAuditDownload(t, databasePath, "primary", "target-primary", "Chapter 1", paths[0])
	insertAuditDownload(t, databasePath, "alternate", "target-alternate", "Chapter 1", paths[1])
	insertAuditDownload(t, databasePath, "other-primary", "other-primary-id", "Chapter 1", paths[2])
	insertAuditDownload(t, databasePath, "other-alternate", "other-alternate-id", "Chapter 1", paths[3])

	result, err := buildReportForTitle(context.Background(), databasePath, root, "target")
	if err != nil {
		t.Fatal(err)
	}
	if result.TrackedFiles != 2 || result.CandidatePairs != 1 || result.ExactPageSequence != 1 || len(result.Pairs) != 1 {
		t.Fatalf("scoped report = tracked %d, candidates %d, exact %d, pairs %d; want 2, 1, 1, 1", result.TrackedFiles, result.CandidatePairs, result.ExactPageSequence, len(result.Pairs))
	}
	if result.Pairs[0].TitleID != "target" {
		t.Fatalf("scoped pair title ID = %q; want target", result.Pairs[0].TitleID)
	}
}

func TestWriteReportRefusesToOverwriteReviewedData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte("keep this"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeReport(path, report{}); err == nil {
		t.Fatal("writeReport overwrote an existing file")
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "keep this" {
		t.Fatalf("existing report changed to %q", contents)
	}
}

func insertAuditDownload(t *testing.T, databasePath, connector, mangaID, title, path string) {
	t.Helper()
	insertAuditDownloadLanguage(t, databasePath, connector, mangaID, title, "en", path)
}

func insertAuditDownloadLanguage(t *testing.T, databasePath, connector, mangaID, title, language, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := domain.CountCBZPages(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO downloaded_chapters VALUES(?,?,?,?,?,?,?,1)`, connector, mangaID, domain.ChapterTitleKey(title, language), title, path, pages, info.Size()); err != nil {
		t.Fatal(err)
	}
}

func writeAuditArchive(t *testing.T, path string, pages ...[]byte) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for index, page := range pages {
		entry, err := archive.Create(filepath.Join("chapter", fmt.Sprintf("%03d.jpg", index+1)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(page); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
