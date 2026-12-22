package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
	_ "modernc.org/sqlite"
)

func TestReportMatchesLegacyFilesWithoutChangingLibrary(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	databasePath := filepath.Join(base, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "fixture", ConnectorName: "Fixture", MangaID: "series-1", Title: "Series"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "series-1", []model.CachedChapter{{ID: "chapter-3", Title: "Chapter 3", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	for _, chapter := range []struct {
		id, title, language string
	}{{"chapter-1", "Chapter 1", "en"}, {"chapter-2", "Chapter 2", "en"}, {"chapter-4a", "Chapter 4", "en"}, {"chapter-4b", "Chapter 4", "en"}, {"chapter-5-en", "Chapter 5", "en"}, {"chapter-5-id", "Chapter 5", "id"}, {"chapter-6", "Chapter 6", ""}} {
		if err := store.SaveChapter(ctx, "fixture", "series-1", chapter.id, chapter.title, chapter.language, "available", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	downloadPath := filepath.Join(base, "downloaded.cbz")
	if err := os.WriteFile(downloadPath, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "series-1", TitleKey: domain.ChapterTitleKey("Chapter 2", "en"),
		Title: "Chapter 2", Path: downloadPath, PageCount: 3,
	}); err != nil {
		t.Fatal(err)
	}
	downloadPath6 := filepath.Join(base, "downloaded-chapter-6.cbz")
	if err := os.WriteFile(downloadPath6, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: "fixture", MangaID: "series-1", TitleKey: domain.ChapterTitleKey("Chapter 6", "en"),
		Title: "Chapter 6", Path: downloadPath6, PageCount: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}

	auditPath := filepath.Join(base, "audit.sqlite")
	manifest, err := sql.Open("sqlite", auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Exec(`CREATE TABLE audit_meta(id INTEGER PRIMARY KEY,source_root TEXT NOT NULL);
CREATE TABLE archives(source_path TEXT PRIMARY KEY,connector TEXT NOT NULL,manga_id TEXT NOT NULL,title TEXT NOT NULL,directory_name TEXT NOT NULL,status TEXT NOT NULL);`); err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Exec(`INSERT INTO audit_meta(id,source_root) VALUES(1,?)`, filepath.Join(base, "legacy")); err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Exec(`INSERT INTO archives(source_path,connector,manga_id,title,directory_name,status) VALUES
('Fixture/Series/Chapter 1.cbz','fixture','series-1','Series','series','matched'),
('Fixture/Series/Chapter 2.cbz','fixture','series-1','Series','series','matched'),
('Fixture/Series/Chapter 3.cbz','fixture','series-1','Series','series','matched'),
('Fixture/Series/Chapter 4.cbz','fixture','series-1','Series','series','matched'),
('Fixture/Series/Chapter 5 (en).cbz','fixture','series-1','Series','series','matched'),
('Fixture/Series/Chapter 6.cbz','fixture','series-1','Series','series','matched'),
('Fixture/Series/Chapter 99.cbz','fixture','series-1','Series','series','matched'),
('Unknown/Series/Chapter 1.cbz','','','Series','','unknown-connector')`); err != nil {
		t.Fatal(err)
	}
	if err := manifest.Close(); err != nil {
		t.Fatal(err)
	}

	result, err := buildReport(ctx, databasePath, auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Archives != 8 || result.ExactTitle != 5 || result.Ambiguous != 1 || result.Unmatched != 1 || result.AlreadyTracked != 2 || result.KnownChapterNoDownloadRow != 3 || result.ByStatus["title-unknown-connector"] != 1 {
		t.Fatalf("chapter report = %+v; want five exact matches including the cached-only chapter, two tracked, three known chapters without download rows, one ambiguous, one unmatched, and one unknown connector", result)
	}
	if len(result.Samples) != 7 {
		t.Fatalf("samples = %+v; want the existing two-per-status sample cap", result.Samples)
	}
	after, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("chapter report changed the library database")
	}
}

func TestArchiveLanguageNarrowsDuplicateChapterTitles(t *testing.T) {
	candidates := []chapterRecord{
		{id: "en", title: "Chapter 5", language: "en"},
		{id: "id", title: "Chapter 5", language: "id"},
	}
	got := candidatesForLanguage(candidates, archiveLanguage("Chapter 5 (English)"))
	if len(got) != 1 || got[0].id != "en" {
		t.Fatalf("English chapter candidate = %+v; want only en", got)
	}
}

func TestOrdinalFallbackIsConservative(t *testing.T) {
	identity := sourceIdentity{connector: "fixture", mangaID: "series-1"}
	index := map[sourceIdentity]map[string][]chapterRecord{
		identity: {"1": {{id: "chapter-1", title: "Chapter 1", language: "en"}}},
	}
	if got := ordinalChapterCandidates(index, identity, "Ch.001"); len(got) != 1 || got[0].id != "chapter-1" {
		t.Fatalf("conservative ordinal fallback = %+v; want Chapter 1", got)
	}
	if got := ordinalChapterCandidates(index, identity, "Chapter 1.5"); len(got) != 0 {
		t.Fatalf("decimal chapter matched whole chapter: %+v", got)
	}
}
