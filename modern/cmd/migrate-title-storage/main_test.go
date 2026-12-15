package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
	_ "modernc.org/sqlite"
)

func TestBlockedReasonCategoryGroupsDynamicDetails(t *testing.T) {
	tests := []struct {
		name   string
		reason string
		want   string
	}{
		{name: "duplicate destination", reason: "multiple source archives resolve to the same title path: /downloads/title/source/en/Chapter 1.cbz", want: "multiple archives share a destination"},
		{name: "missing source", reason: "source file is missing or unreadable: stat /downloads/old.cbz: no such file or directory", want: "source missing or unreadable"},
		{name: "existing destination", reason: "destination already exists; refusing to overwrite it", want: "destination already exists"},
		{name: "missing mapping", reason: "no canonical title mapping exists for this source bookmark", want: "missing canonical title mapping"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := blockedReasonCategory(test.reason); got != test.want {
				t.Fatalf("blockedReasonCategory(%q) = %q; want %q", test.reason, got, test.want)
			}
		})
	}
}

func TestBlockedMoveReportShowsCanonicalBookmarkReferences(t *testing.T) {
	move := fileMove{
		Connector:  "mangadex",
		SourcePath: "/downloads/shared.cbz",
		TargetPath: "/downloads/Title/mangadex/source/en/shared.cbz",
		Error:      "one archive path is referenced by different source bookmarks",
		DBRefsJSON: `[{"table":"downloaded_chapters","connector":"mangadex","mangaId":"manga-a","titleKey":"Chapter 1 lang en"},{"table":"chapters","connector":"mangadex","mangaId":"manga-b","chapterId":"chapter-b","language":"en"}]`,
	}
	titleIDs := map[string]string{
		canonicalSourceKey("mangadex", "manga-a"): "title-a",
		canonicalSourceKey("mangadex", "manga-b"): "title-b",
	}
	got := blockedMoveReport(move, titleIDs)
	if len(got.References) != 2 {
		t.Fatalf("blocked move references = %+v; want both source bookmarks", got.References)
	}
	if got.References[0].MangaID != "manga-a" || got.References[0].CanonicalTitleID != "title-a" || got.References[1].MangaID != "manga-b" || got.References[1].CanonicalTitleID != "title-b" {
		t.Fatalf("blocked move references = %+v; want sorted canonical source identities", got.References)
	}
}

func TestTitleStorageMigrationPreservesLibraryStateAndCanRollback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	downloadRoot := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloadRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	bookmark := model.Bookmark{Connector: "fixture", ConnectorName: "Fixture", MangaID: "series-1", Title: "Series One"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(downloadRoot, "Fixture", "Series One", "Chapter 2.cbz")
	relativeDBPath := filepath.Join("Fixture", "Series One", "Chapter 2.cbz")
	if err := os.MkdirAll(filepath.Dir(oldPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath, []byte("chapter archive fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	titleKey := domain.ChapterTitleKey("Chapter 2", "en")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: "Chapter 2", Path: relativeDBPath, PageCount: 3}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-2", "Chapter 2", "en", "downloaded", oldPath, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, bookmark.Connector, bookmark.MangaID, "chapter-2", titleKey, "Chapter 2"); err != nil {
		t.Fatal(err)
	}
	beforeProgress, foundProgress, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !foundProgress {
		t.Fatal(err)
	}
	canonical, err := store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "state", "title-migration.sqlite")
	config := options{database: databasePath, root: downloadRoot, manifest: manifest}
	planned, err := createPlan(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if planned.Planned != 1 || planned.Blocked != 0 {
		t.Fatalf("plan = %+v; want one safe file move", planned)
	}
	report, err := reportPlan(ctx, config)
	if err != nil || report.Plan == nil || report.Plan.Total != 1 || len(report.Plan.SampleMoves) != 1 {
		t.Fatalf("migration report = %+v err=%v; want one reviewed source/target path", report, err)
	}
	if _, err := applyPlan(ctx, config); err != nil {
		t.Fatal(err)
	}
	verified, err := verifyPlan(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if verified.Verified != 1 {
		t.Fatalf("verification = %+v; want one verified move", verified)
	}
	newPath := filepath.Join(domain.CanonicalTitleSourceDirectory(downloadRoot, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, "en"), "Chapter 2.cbz")
	if content, err := os.ReadFile(newPath); err != nil || string(content) != "chapter archive fixture" {
		t.Fatalf("moved archive content = %q, err=%v", content, err)
	}
	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	downloaded, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
	if err != nil || downloaded.Path != newPath || downloaded.PageCount != 3 {
		t.Fatalf("downloaded record = %+v err=%v; want canonical path and original page count", downloaded, err)
	}
	state, chapterPath, foundChapter, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-2", "en")
	if err != nil || !foundChapter || state != "downloaded" || chapterPath != newPath {
		t.Fatalf("chapter state = %q path=%q found=%v err=%v; want downloaded at canonical path", state, chapterPath, foundChapter, err)
	}
	afterProgress, foundProgress, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !foundProgress || afterProgress.TitleKey != beforeProgress.TitleKey || afterProgress.Page != beforeProgress.Page || afterProgress.Status != beforeProgress.Status {
		t.Fatalf("reading progress changed: before=%+v after=%+v err=%v", beforeProgress, afterProgress, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	rolledBack, err := rollbackPlan(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if rolledBack.RolledBack != 1 {
		t.Fatalf("rollback = %+v; want one restored file", rolledBack)
	}
	rollbackVerified, err := verifyRollbackPlan(ctx, config)
	if err != nil || rollbackVerified.RolledBack != 1 {
		t.Fatalf("rollback verification = %+v err=%v; want one verified original path", rollbackVerified, err)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("original path was not restored: %v", err)
	}
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatalf("canonical path still exists after rollback: %v", err)
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	var restoredDownloadPath, restoredChapterPath string
	if err := db.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, bookmark.Connector, bookmark.MangaID, titleKey).Scan(&restoredDownloadPath); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, bookmark.Connector, bookmark.MangaID, "chapter-2", "en").Scan(&restoredChapterPath); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if restoredDownloadPath != relativeDBPath || restoredChapterPath != oldPath {
		t.Fatalf("database paths after rollback = downloaded %q, chapter %q; want relative %q and absolute %q", restoredDownloadPath, restoredChapterPath, relativeDBPath, oldPath)
	}
	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	state, chapterPath, foundChapter, err = store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-2", "en")
	if err != nil || !foundChapter || state != "downloaded" || chapterPath != oldPath {
		t.Fatalf("chapter-state path after rollback = %q %q found=%v err=%v; want original absolute path", state, chapterPath, foundChapter, err)
	}
	afterProgress, foundProgress, err = store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !foundProgress || afterProgress.TitleKey != beforeProgress.TitleKey || afterProgress.Page != beforeProgress.Page || afterProgress.Status != beforeProgress.Status {
		t.Fatalf("reading progress changed after rollback: before=%+v after=%+v err=%v", beforeProgress, afterProgress, err)
	}
}

func TestTitleStoragePlannerBlocksMissingFilesAndDestinationCollisions(t *testing.T) {
	root := t.TempDir()
	oldPath := filepath.Join(root, "legacy", "old.cbz")
	move := &candidate{connector: "fixture", mangaID: "series-1", titleKey: "chapter 1 lang en", title: "Chapter 1", language: "en", directoryName: "Title", oldPath: oldPath, state: "planned"}
	move.targetPath = filepath.Join(domain.CanonicalTitleSourceDirectory(root, move.directoryName, move.connector, move.mangaID, move.language), filepath.Base(oldPath))
	if err := os.MkdirAll(filepath.Dir(oldPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(move.targetPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(move.targetPath, []byte("pre-existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := inspectCandidates(root, []*candidate{move}); err != nil {
		t.Fatal(err)
	}
	if move.state != "blocked" || !strings.Contains(move.reason, "destination already exists") {
		t.Fatalf("collision plan = %+v; want blocked without overwriting the destination", move)
	}
	if content, err := os.ReadFile(move.targetPath); err != nil || string(content) != "pre-existing" {
		t.Fatalf("collision target changed: %q err=%v", content, err)
	}
	missing := &candidate{connector: "fixture", mangaID: "series-1", titleKey: "chapter 2 lang en", title: "Chapter 2", language: "en", directoryName: "Title", oldPath: filepath.Join(root, "missing.cbz"), state: "planned"}
	if err := inspectCandidates(root, []*candidate{missing}); err != nil {
		t.Fatal(err)
	}
	if missing.state != "blocked" || !strings.Contains(missing.reason, "source file is missing") {
		t.Fatalf("missing-source plan = %+v; want blocked", missing)
	}

	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "outside.cbz"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(root, "escape")
	if err := os.Symlink(external, symlinkPath); err != nil {
		t.Fatal(err)
	}
	escaping := &candidate{connector: "fixture", mangaID: "series-1", titleKey: "chapter 3 lang en", title: "Chapter 3", language: "en", directoryName: "Title", oldPath: filepath.Join(symlinkPath, "outside.cbz"), state: "planned"}
	if err := inspectCandidates(root, []*candidate{escaping}); err != nil {
		t.Fatal(err)
	}
	if escaping.state != "blocked" || !strings.Contains(escaping.reason, "outside the configured download root") {
		t.Fatalf("symlink escape plan = %+v; want blocked outside-root path", escaping)
	}
}
