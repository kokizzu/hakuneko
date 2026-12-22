package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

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

func TestRecordedFileMismatchReportsChangedIdentityFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.cbz")
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("fixture stat has no filesystem identity")
	}
	move := fileMove{
		Device:     uint64(stat.Dev),
		Inode:      stat.Ino,
		Size:       info.Size(),
		ModifiedNS: info.ModTime().UnixNano(),
	}
	if got := recordedFileMismatch(info, move); got != "" {
		t.Fatalf("matching file identity mismatch = %q", got)
	}

	move.Inode++
	got := recordedFileMismatch(info, move)
	if !strings.Contains(got, "inode expected=") || !strings.Contains(got, "actual=") {
		t.Fatalf("changed inode diagnostic = %q; want expected and actual inode", got)
	}
	if sameRecordedFile(info, move) {
		t.Fatal("strict file identity accepted a changed inode")
	}
	if !sameArchiveAfterRemount(info, move) {
		t.Fatal("post-remount identity rejected unchanged archive metadata")
	}
	if strings.Contains(got, "size expected=") || strings.Contains(got, "mtime_ns expected=") || strings.Contains(got, "device expected=") {
		t.Fatalf("changed inode diagnostic reports unrelated fields: %q", got)
	}

	for name, mutate := range map[string]func(*fileMove){
		"size":   func(move *fileMove) { move.Size++ },
		"mtime":  func(move *fileMove) { move.ModifiedNS++ },
		"device": func(move *fileMove) { move.Device++ },
	} {
		t.Run(name, func(t *testing.T) {
			changed := move
			mutate(&changed)
			if sameArchiveAfterRemount(info, changed) {
				t.Fatalf("post-remount identity accepted changed %s", name)
			}
		})
	}
}

func TestCanonicalPathReferenceErrorIdentifiesStoredDatabaseRow(t *testing.T) {
	for _, test := range []struct {
		name       string
		table      string
		keyLabel   string
		wantFields []string
	}{
		{name: "downloaded archive", table: "downloaded_chapters", keyLabel: "titleKey", wantFields: []string{"connector=\"fixture\"", "mangaId=\"series-1\"", "titleKey=\"chapter 4 lang en\"", "language=\"en\""}},
		{name: "chapter row", table: "chapters", keyLabel: "chapterId", wantFields: []string{"connector=\"fixture\"", "mangaId=\"series-1\"", "chapterId=\"chapter-4\"", "language=\"en\""}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := canonicalPathReferenceError(test.table, "fixture", "series-1", map[string]string{"downloaded_chapters": "chapter 4 lang en", "chapters": "chapter-4"}[test.table], "en", errors.New("bad archive path"))
			for _, field := range test.wantFields {
				if !strings.Contains(got.Error(), field) {
					t.Errorf("canonical path error %q does not contain %q", got, field)
				}
			}
			if !strings.Contains(got.Error(), "bad archive path") {
				t.Errorf("canonical path error %q does not wrap the cause", got)
			}
			if !strings.Contains(got.Error(), test.keyLabel+"=") {
				t.Errorf("canonical path error %q does not identify its row key", got)
			}
		})
	}
}

func TestReconcileAlreadyPathReferencesSkipsDeletedRows(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	bookmark := model.Bookmark{Connector: "fixture", ConnectorName: "Fixture", MangaID: "series-1", Title: "Fixture Series"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join("legacy", "Chapter 2.cbz")
	titleKey := domain.ChapterTitleKey("Chapter 2", "en")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: "Chapter 2", Path: oldPath, PageCount: 3}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	live, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	ref := databasePathReference{Table: "downloaded_chapters", Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Path: oldPath}
	target := filepath.Join(root, "Fixture Series", "fixture", "source", "en", "Chapter 2.cbz")
	if err := reconcileAlreadyPathRefs(ctx, live, []databasePathReference{ref}, target); err != nil {
		t.Fatalf("reconcile existing legacy path: %v", err)
	}
	if err := verifyDatabasePathRefs(ctx, live, []databasePathReference{ref}, target); err != nil {
		t.Fatalf("verify reconciled path: %v", err)
	}
	if err := restoreAlreadyPathRefs(ctx, live, []databasePathReference{ref}, target); err != nil {
		t.Fatalf("restore reconciled path: %v", err)
	}
	if err := verifyDatabasePathRefs(ctx, live, []databasePathReference{ref}, oldPath); err != nil {
		t.Fatalf("verify restored path: %v", err)
	}
	if err := reconcileAlreadyPathRefs(ctx, live, []databasePathReference{ref}, target); err != nil {
		t.Fatalf("reconcile path after restore: %v", err)
	}
	if _, err := live.ExecContext(ctx, `DELETE FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, ref.Connector, ref.MangaID, ref.TitleKey); err != nil {
		t.Fatal(err)
	}
	if err := reconcileAlreadyPathRefs(ctx, live, []databasePathReference{ref}, target); err != nil {
		t.Fatalf("reconcile a deleted bookmark reference: %v; want missing rows ignored", err)
	}
	if err := verifyExistingDatabasePathRefs(ctx, live, []databasePathReference{ref}, target); err != nil {
		t.Fatalf("verify after a bookmark reference was deleted: %v; want missing rows ignored", err)
	}
	if _, err := live.ExecContext(ctx, `INSERT INTO downloaded_chapters(connector,manga_id,title_key,title,download_path,page_count,discovered_at,downloaded_at) VALUES(?,?,?,?,?,?,?,?)`, ref.Connector, ref.MangaID, ref.TitleKey, "Chapter 2", "other/path.cbz", 3, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := reconcileAlreadyPathRefs(ctx, live, []databasePathReference{ref}, target); err == nil || !strings.Contains(err.Error(), "changed unexpectedly") {
		t.Fatalf("reconcile unexpected live path error = %v; want a guarded conflict", err)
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

func TestAddCandidateAllowsSharedArchiveOnlyWithinSameCanonicalTitleAndLanguage(t *testing.T) {
	root := t.TempDir()
	oldPath := filepath.Join(root, "shared.cbz")
	candidates := make(map[string]*candidate)
	shared := addCandidate(candidates, root, "mangadex", "source-a", "Chapter 1 lang en", "Chapter 1", "en", "Shared Title", oldPath)
	shared = addCandidate(candidates, root, "mangadex", "source-b", "Chapter 1 lang en", "Chapter 1", "en", "Shared Title", oldPath)
	if shared.state != "planned" || shared.reason != "" {
		t.Fatalf("same-title shared archive = %+v; want one planned shared move", shared)
	}

	conflicting := make(map[string]*candidate)
	item := addCandidate(conflicting, root, "mangadex", "source-a", "Chapter 1 lang en", "Chapter 1", "en", "Shared Title", oldPath)
	item = addCandidate(conflicting, root, "mangadex", "source-b", "Chapter 1 lang en", "Chapter 1", "en", "Different Title", oldPath)
	if item.state != "blocked" || !strings.Contains(item.reason, "different canonical title directories") {
		t.Fatalf("cross-title shared archive = %+v; want blocked", item)
	}

	conflicting = make(map[string]*candidate)
	item = addCandidate(conflicting, root, "mangadex", "source-a", "Chapter 1 lang en", "Chapter 1", "en", "Shared Title", oldPath)
	item = addCandidate(conflicting, root, "mangadex", "source-b", "Chapter 1 lang id", "Chapter 1", "id", "Shared Title", oldPath)
	if item.state != "blocked" || !strings.Contains(item.reason, "different languages") {
		t.Fatalf("cross-language shared archive = %+v; want blocked", item)
	}
}

func TestDuplicateTargetsUseSafeStableVariantDirectories(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "Title", "fixture", "source", "en", "Chapter 1.cbz")
	candidates := []*candidate{
		{oldPath: filepath.Join(root, "legacy-a", "Chapter 1.cbz"), targetPath: target, state: "planned"},
		{oldPath: filepath.Join(root, "legacy-b", "Chapter 1.cbz"), targetPath: target, state: "planned"},
	}
	if err := markDuplicateTargets(candidates); err != nil {
		t.Fatal(err)
	}
	if candidates[0].state != "planned" || candidates[1].state != "planned" || candidates[0].targetPath == candidates[1].targetPath {
		t.Fatalf("duplicate target plan = %+v; want unique planned targets", candidates)
	}
	for _, item := range candidates {
		if !item.variantPath || filepath.Base(item.targetPath) != filepath.Base(target) || filepath.Base(filepath.Dir(filepath.Dir(item.targetPath))) != "_variants" {
			t.Fatalf("variant path = %q; want original basename under _variants/<stable-id>", item.targetPath)
		}
	}
	if candidates[0].targetPath != collisionVariantPath(target, candidates[0].oldPath) {
		t.Fatalf("variant path is not stable: %q", candidates[0].targetPath)
	}
	if err := os.MkdirAll(filepath.Dir(candidates[0].targetPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(candidates[0].targetPath, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := inspectVariantTargets(root, candidates); err != nil {
		t.Fatal(err)
	}
	if candidates[0].state != "blocked" || !strings.Contains(candidates[0].reason, "destination already exists") || candidates[1].state != "planned" {
		t.Fatalf("variant target checks = %+v; want only the pre-existing target blocked", candidates)
	}
}

func TestCanonicalArchiveDirectoryAllowsSameTitleSourcesAndVariants(t *testing.T) {
	root := t.TempDir()
	sourceA := filepath.Join(root, "Title", "connector-a", "source-a", "en")
	sourceB := filepath.Join(root, "Title", "connector-b", "source-b", "en")
	allowed := []string{sourceA, sourceB}
	for _, path := range []string{
		filepath.Join(sourceA, "Chapter 1.cbz"),
		filepath.Join(sourceB, "_variants", "deadbeef", "Chapter 1.cbz"),
	} {
		if !canonicalArchiveDirectoryAllowed(path, allowed) {
			t.Errorf("canonical path %q was rejected", path)
		}
	}
	for _, path := range []string{
		filepath.Join(root, "Other Title", "connector-a", "source-a", "en", "Chapter 1.cbz"),
		filepath.Join(sourceA, "_variants", "deadbeef", "nested", "Chapter 1.cbz"),
	} {
		if canonicalArchiveDirectoryAllowed(path, allowed) {
			t.Errorf("noncanonical path %q was accepted", path)
		}
	}
	if got := canonicalPathLanguage("chapter 1 lang EN", ""); got != "en" {
		t.Fatalf("canonicalPathLanguage fallback = %q; want en", got)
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
	sharedBookmark := model.Bookmark{Connector: "fixture", ConnectorName: "Fixture", MangaID: "series-2", Title: "Series One"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{sharedBookmark}); err != nil {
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
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{Connector: sharedBookmark.Connector, MangaID: sharedBookmark.MangaID, TitleKey: titleKey, Title: "Chapter 2", Path: oldPath, PageCount: 3}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, sharedBookmark.Connector, sharedBookmark.MangaID, "chapter-2", "Chapter 2", "en", "downloaded", oldPath, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, bookmark.Connector, bookmark.MangaID, "chapter-2", titleKey, "Chapter 2"); err != nil {
		t.Fatal(err)
	}
	beforeProgress, foundProgress, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !foundProgress {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, sharedBookmark.Connector, sharedBookmark.MangaID, "chapter-2", titleKey, "Chapter 2"); err != nil {
		t.Fatal(err)
	}
	beforeSharedProgress, foundSharedProgress, err := store.GetReadingProgress(ctx, sharedBookmark.Connector, sharedBookmark.MangaID)
	if err != nil || !foundSharedProgress {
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
	listed, err := listPlan(ctx, config)
	if err != nil || listed.Planned != 1 || len(listed.Items) != 1 {
		t.Fatalf("planned move listing = %+v err=%v; want one exact move", listed, err)
	}
	if listed.Items[0].Source != oldPath || listed.Items[0].Target != filepath.Join(domain.CanonicalTitleSourceDirectory(downloadRoot, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, "en"), "Chapter 2.cbz") || listed.Items[0].Bytes != int64(len("chapter archive fixture")) {
		t.Fatalf("planned move listing = %+v; want exact source, canonical target, and file size", listed.Items[0])
	}
	sourceInfo, err := os.Stat(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	changedModTime := sourceInfo.ModTime().Add(time.Second)
	if err := os.Chtimes(oldPath, changedModTime, changedModTime); err != nil {
		t.Fatal(err)
	}
	stale, err := listPlan(ctx, config)
	if err != nil || len(stale.Items) != 1 || !strings.Contains(stale.Items[0].SourceMismatch, "mtime_ns expected=") {
		t.Fatalf("stale planned move listing = %+v err=%v; want recorded/current source metadata mismatch", stale, err)
	}
	if _, err := applyPlan(ctx, config); err == nil || !strings.Contains(err.Error(), "mtime_ns expected=") {
		t.Fatalf("apply with changed source metadata error = %v; want a guarded mtime mismatch", err)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("source changed during guarded apply: %v", err)
	}
	if err := os.Chtimes(oldPath, sourceInfo.ModTime(), sourceInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	replacementPath := oldPath + ".replacement"
	if err := os.WriteFile(replacementPath, []byte("chapter archive fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacementPath, sourceInfo.ModTime(), sourceInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacementPath, oldPath); err != nil {
		t.Fatal(err)
	}
	remounted, err := listPlan(ctx, config)
	if err != nil || len(remounted.Items) != 1 || !strings.Contains(remounted.Items[0].SourceMismatch, "inode expected=") {
		t.Fatalf("remounted planned move listing = %+v err=%v; want inode-only source mismatch", remounted, err)
	}
	applied, err := applyPlan(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Moved != 1 || applied.InodeRemapped != 1 {
		t.Fatalf("apply summary = %+v; want one moved archive with one SSHFS inode remap", applied)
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
	sharedDownloaded, err := store.GetDownloadedChapter(ctx, sharedBookmark.Connector, sharedBookmark.MangaID, titleKey)
	if err != nil || sharedDownloaded.Path != newPath || sharedDownloaded.PageCount != 3 {
		t.Fatalf("shared downloaded record = %+v err=%v; want shared canonical path and original page count", sharedDownloaded, err)
	}
	sharedState, sharedChapterPath, foundSharedChapter, err := store.ChapterState(ctx, sharedBookmark.Connector, sharedBookmark.MangaID, "chapter-2", "en")
	if err != nil || !foundSharedChapter || sharedState != "downloaded" || sharedChapterPath != newPath {
		t.Fatalf("shared chapter state = %q path=%q found=%v err=%v; want downloaded at canonical path", sharedState, sharedChapterPath, foundSharedChapter, err)
	}
	afterProgress, foundProgress, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !foundProgress || afterProgress.TitleKey != beforeProgress.TitleKey || afterProgress.Page != beforeProgress.Page || afterProgress.Status != beforeProgress.Status {
		t.Fatalf("reading progress changed: before=%+v after=%+v err=%v", beforeProgress, afterProgress, err)
	}
	afterSharedProgress, foundSharedProgress, err := store.GetReadingProgress(ctx, sharedBookmark.Connector, sharedBookmark.MangaID)
	if err != nil || !foundSharedProgress || afterSharedProgress.TitleKey != beforeSharedProgress.TitleKey || afterSharedProgress.Page != beforeSharedProgress.Page || afterSharedProgress.Status != beforeSharedProgress.Status {
		t.Fatalf("shared reading progress changed: before=%+v after=%+v err=%v", beforeSharedProgress, afterSharedProgress, err)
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
	var restoredSharedDownloadPath, restoredSharedChapterPath string
	if err := db.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, bookmark.Connector, bookmark.MangaID, titleKey).Scan(&restoredDownloadPath); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, bookmark.Connector, bookmark.MangaID, "chapter-2", "en").Scan(&restoredChapterPath); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, sharedBookmark.Connector, sharedBookmark.MangaID, titleKey).Scan(&restoredSharedDownloadPath); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, sharedBookmark.Connector, sharedBookmark.MangaID, "chapter-2", "en").Scan(&restoredSharedChapterPath); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if restoredDownloadPath != relativeDBPath || restoredChapterPath != oldPath || restoredSharedDownloadPath != oldPath || restoredSharedChapterPath != oldPath {
		t.Fatalf("database paths after rollback = downloaded %q/%q, chapter %q/%q; want relative %q and absolute %q for both shared records", restoredDownloadPath, restoredSharedDownloadPath, restoredChapterPath, restoredSharedChapterPath, relativeDBPath, oldPath)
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
	sharedState, sharedChapterPath, foundSharedChapter, err = store.ChapterState(ctx, sharedBookmark.Connector, sharedBookmark.MangaID, "chapter-2", "en")
	if err != nil || !foundSharedChapter || sharedState != "downloaded" || sharedChapterPath != oldPath {
		t.Fatalf("shared chapter-state path after rollback = %q %q found=%v err=%v; want original absolute path", sharedState, sharedChapterPath, foundSharedChapter, err)
	}
	afterProgress, foundProgress, err = store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !foundProgress || afterProgress.TitleKey != beforeProgress.TitleKey || afterProgress.Page != beforeProgress.Page || afterProgress.Status != beforeProgress.Status {
		t.Fatalf("reading progress changed after rollback: before=%+v after=%+v err=%v", beforeProgress, afterProgress, err)
	}
	afterSharedProgress, foundSharedProgress, err = store.GetReadingProgress(ctx, sharedBookmark.Connector, sharedBookmark.MangaID)
	if err != nil || !foundSharedProgress || afterSharedProgress.TitleKey != beforeSharedProgress.TitleKey || afterSharedProgress.Page != beforeSharedProgress.Page || afterSharedProgress.Status != beforeSharedProgress.Status {
		t.Fatalf("shared reading progress changed after rollback: before=%+v after=%+v err=%v", beforeSharedProgress, afterSharedProgress, err)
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
