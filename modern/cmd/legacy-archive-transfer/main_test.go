package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
	_ "modernc.org/sqlite"
)

type sqliteBusyTestError int

func (err sqliteBusyTestError) Error() string { return "test SQLite error" }
func (err sqliteBusyTestError) Code() int     { return int(err) }

func TestArchivePageSequenceDigestUsesReaderOrderAndBytes(t *testing.T) {
	base := t.TempDir()
	pageA := []byte("same image bytes A")
	pageB := []byte("same image bytes B")
	first := filepath.Join(base, "first.cbz")
	second := filepath.Join(base, "second.cbz")
	swapped := filepath.Join(base, "swapped.cbz")
	changed := filepath.Join(base, "changed.cbz")
	writeTestPageArchive(t, first, []testArchivePage{{name: "001.jpg", data: pageA}, {name: "002.jpg", data: pageB}})
	writeTestPageArchive(t, second, []testArchivePage{{name: "cover.webp", data: pageA}, {name: "page.png", data: pageB}})
	writeTestPageArchive(t, swapped, []testArchivePage{{name: "page1.jpg", data: pageB}, {name: "page2.jpg", data: pageA}})
	writeTestPageArchive(t, changed, []testArchivePage{{name: "page1.jpg", data: pageA}, {name: "page2.jpg", data: []byte("changed image bytes")}})

	firstDigest, firstCount, err := archivePageSequenceDigest(first)
	if err != nil {
		t.Fatal(err)
	}
	secondDigest, secondCount, err := archivePageSequenceDigest(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstCount != 2 || secondCount != 2 || firstDigest != secondDigest {
		t.Fatalf("same reader pages = (%d, %s), (%d, %s); want two equal page sequences", firstCount, firstDigest, secondCount, secondDigest)
	}

	for _, path := range []string{swapped, changed} {
		digest, count, err := archivePageSequenceDigest(path)
		if err != nil {
			t.Fatal(err)
		}
		if count != 2 || digest == firstDigest {
			t.Fatalf("different reader pages in %s = (%d, %s); want two pages with a different sequence digest", path, count, digest)
		}
	}
}

func TestCompareExactArchivePairUsesOrderedPageDigestAndDoesNotOverwriteReport(t *testing.T) {
	base := t.TempDir()
	pageA := []byte("same image bytes A")
	pageB := []byte("same image bytes B")
	source := filepath.Join(base, "source.cbz")
	samePages := filepath.Join(base, "same-pages-different-container.cbz")
	differentPages := filepath.Join(base, "different-pages.cbz")
	writeTestPageArchive(t, source, []testArchivePage{{name: "001.jpg", data: pageA}, {name: "002.jpg", data: pageB}})
	writeTestPageArchive(t, samePages, []testArchivePage{{name: "cover.webp", data: pageA}, {name: "page.png", data: pageB}})
	writeTestPageArchive(t, differentPages, []testArchivePage{{name: "page1.jpg", data: pageB}, {name: "page2.jpg", data: pageA}})

	matched, err := compareExactArchivePairPaths(source, samePages)
	if err != nil {
		t.Fatal(err)
	}
	if !matched.SamePageSequence || matched.SameArchiveBytes || matched.SourcePageCount != 2 || matched.TargetPageCount != 2 || matched.SourcePageSequenceSHA256 != matched.TargetPageSequenceSHA256 {
		t.Fatalf("same ordered page report = %+v; want matching pages in different archive containers", matched)
	}

	different, err := compareExactArchivePairPaths(source, differentPages)
	if err != nil {
		t.Fatal(err)
	}
	if different.SamePageSequence || different.SourcePageSequenceSHA256 == different.TargetPageSequenceSHA256 {
		t.Fatalf("different ordered page report = %+v; want a nonmatching sequence", different)
	}

	reportPath := filepath.Join(base, "comparison.json")
	if err := writeExactArchivePairReport(reportPath, matched); err != nil {
		t.Fatal(err)
	}
	firstContents, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeExactArchivePairReport(reportPath, different); err == nil {
		t.Fatal("report writer overwrote an existing comparison")
	}
	secondContents, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstContents) != string(secondContents) {
		t.Fatal("failed report overwrite changed the saved comparison")
	}
}

func TestCompareBlockedPageConflictsRequiresExactDatabaseTarget(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.Compared != 1 || report.SamePageSequence != 1 || report.SafeDuplicateCopy != 1 || len(report.Items) != 1 || !report.Items[0].SourceHashMatchesPlan || !report.Items[0].SafeDuplicateCopy {
		t.Fatalf("conflict report = %+v; want one exact page duplicate whose database row points to the canonical target", report)
	}
}

func TestComparePlanTimeTargetExistsConflictRequiresExactDatabaseTarget(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	setPlanTimeTargetExistsConflict(t, fixture)

	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.Compared != 1 || report.SamePageSequence != 1 || report.SafeDuplicateCopy != 1 || len(report.Items) != 1 || !report.Items[0].SourceHashMatchesPlan || !report.Items[0].SafeDuplicateCopy {
		t.Fatalf("plan-time target conflict report = %+v; want one exact page duplicate whose database row points to the canonical target", report)
	}
}

func TestComparePlanTimeTargetConflictFindsDatabaseRowByExactPathWhenTitleKeyDiffers(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	setPlanTimeTargetExistsConflict(t, fixture)
	planDB, err := sql.Open("sqlite", fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`UPDATE transfer_items SET title_key=? WHERE source_path=?`, domain.ChapterTitleKey("Chapter 1", "id"), fixture.sourcePath); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}

	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.Compared != 1 || report.SamePageSequence != 1 || report.SafeDuplicateCopy != 1 || !report.Items[0].SafeDuplicateCopy || report.Items[0].TargetRecordedTitleKey != fixture.titleKey {
		t.Fatalf("different-title-key exact-path report = %+v; want one verified exact duplicate recorded at the exact target path", report)
	}
	reportPath := writeConflictComparisonReport(t, fixture.base, report)
	result, err := applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil || result.Removed != 1 || result.Failed != 0 {
		t.Fatalf("different-title-key exact-path cleanup = %+v, err=%v; want one source copy removed after target-path recheck", result, err)
	}
}

func TestApplyReviewedPlanTimeTargetExistsDuplicatePreservesReadingProgress(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	setPlanTimeTargetExistsConflict(t, fixture)
	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.SafeDuplicateCopy != 1 {
		t.Fatalf("plan-time target conflict report = %+v; want one verified duplicate", report)
	}
	reportPath := writeConflictComparisonReport(t, fixture.base, report)

	result, err := applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Selected != 1 || result.Removed != 1 || result.Failed != 0 {
		t.Fatalf("plan-time duplicate cleanup = %+v; want one exact source removed and no failures", result)
	}
	if _, err := os.Lstat(fixture.sourcePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified duplicate source still exists or has an unexpected stat error: %v", err)
	}

	store, err := model.Open(fixture.databasePath)
	if err != nil {
		t.Fatal(err)
	}
	downloaded, err := store.GetDownloadedChapter(context.Background(), "fixture", "series-1", fixture.titleKey)
	if err != nil || downloaded.Path != fixture.targetPath || downloaded.PageCount != 2 {
		t.Fatalf("canonical download after plan-time duplicate cleanup = %+v, err=%v", downloaded, err)
	}
	progress, found, err := store.GetReadingProgress(context.Background(), "fixture", "series-1")
	if err != nil || !found || progress.ChapterID != "chapter-1" || progress.Page != 1 {
		t.Fatalf("reading progress after plan-time duplicate cleanup = %+v found=%v err=%v; want unchanged chapter 1 page 1", progress, found, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	result, err = applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil || result.AlreadyApplied != 1 || result.Removed != 0 || result.Failed != 0 {
		t.Fatalf("repeated plan-time duplicate cleanup = %+v, err=%v; want an idempotent already-applied result", result, err)
	}
}

func TestApplyReviewedPlanTimeTargetExistsConflictPreservesChangedSource(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	setPlanTimeTargetExistsConflict(t, fixture)
	writeTestPageArchive(t, fixture.sourcePath, []testArchivePage{{name: "changed.jpg", data: []byte("changed since plan")}})
	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.Compared != 1 || report.SafeDuplicateCopy != 0 || report.Items[0].Reason == "" {
		t.Fatalf("changed-source comparison = %+v; want one preserved conflict and no safe duplicate", report)
	}
	reportPath := writeConflictComparisonReport(t, fixture.base, report)

	result, err := applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Selected != 0 || result.Removed != 0 || result.Preserved != 1 || result.Failed != 0 {
		t.Fatalf("changed-source cleanup = %+v; want one preserved source and no removal", result)
	}
	if _, err := os.Stat(fixture.sourcePath); err != nil {
		t.Fatalf("changed legacy source was removed: %v", err)
	}
}

func setPlanTimeTargetExistsConflict(t *testing.T, fixture blockedConflictFixture) {
	t.Helper()
	planDB, err := sql.Open("sqlite", fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`UPDATE transfer_items SET status='blocked-target-exists',reason='canonical target already exists and needs hash comparison',apply_status='pending',apply_error='',content_hash='' WHERE source_path=?`, fixture.sourcePath); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestApplyReviewedConflictRemovesExactSourceAndPreservesReadingProgress(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	reportPath := writeConflictComparisonReport(t, fixture.base, report)

	result, err := applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Selected != 1 || result.Removed != 1 || result.Failed != 0 {
		t.Fatalf("conflict cleanup result = %+v; want one exact source removed and no failures", result)
	}
	if _, err := os.Lstat(fixture.sourcePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified duplicate source still exists or has an unexpected stat error: %v", err)
	}
	if info, err := os.Lstat(fixture.targetPath); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("canonical archive = %v, err=%v; want preserved regular file", info, err)
	}

	store, err := model.Open(fixture.databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	downloaded, err := store.GetDownloadedChapter(context.Background(), "fixture", "series-1", fixture.titleKey)
	if err != nil || downloaded.Path != fixture.targetPath || downloaded.PageCount != 2 {
		t.Fatalf("canonical download after duplicate cleanup = %+v, err=%v", downloaded, err)
	}
	progress, found, err := store.GetReadingProgress(context.Background(), "fixture", "series-1")
	if err != nil || !found || progress.ChapterID != "chapter-1" || progress.Page != 1 {
		t.Fatalf("reading progress after duplicate cleanup = %+v found=%v err=%v; want unchanged chapter 1 page 1", progress, found, err)
	}

	result, err = applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil || result.AlreadyApplied != 1 || result.Removed != 0 || result.Failed != 0 {
		t.Fatalf("repeated conflict cleanup = %+v, err=%v; want an idempotent already-applied result", result, err)
	}
}

func TestApplyReviewedConflictKeepsSourceWhenItChangedAfterReview(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	reportPath := writeConflictComparisonReport(t, fixture.base, report)
	writeTestPageArchive(t, fixture.sourcePath, []testArchivePage{{name: "new-page.jpg", data: []byte("changed page")}})

	result, err := applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Selected != 1 || result.Removed != 0 || result.Failed != 1 {
		t.Fatalf("changed-source conflict cleanup = %+v; want one preserved source and one failure", result)
	}
	if _, err := os.Stat(fixture.sourcePath); err != nil {
		t.Fatalf("changed legacy source was removed: %v", err)
	}
}

func TestApplyReviewedConflictKeepsSourceWhenDatabaseTargetChangesAfterReview(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	report, err := compareBlockedPageConflicts(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	reportPath := writeConflictComparisonReport(t, fixture.base, report)
	otherTarget := filepath.Join(fixture.base, "other-target.cbz")
	writeTestPageArchive(t, otherTarget, []testArchivePage{{name: "001.jpg", data: []byte("different chapter")}})
	library, err := sql.Open("sqlite", fixture.databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.Exec(`UPDATE downloaded_chapters SET download_path=? WHERE connector='fixture' AND manga_id='series-1' AND title_key=?`, otherTarget, fixture.titleKey); err != nil {
		_ = library.Close()
		t.Fatal(err)
	}
	if err := library.Close(); err != nil {
		t.Fatal(err)
	}

	result, err := applyReviewedConflictDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Removed != 0 || result.Failed != 1 {
		t.Fatalf("database-changed conflict cleanup = %+v; want source preserved and one failure", result)
	}
	if _, err := os.Stat(fixture.sourcePath); err != nil {
		t.Fatalf("legacy source was removed after the database target changed: %v", err)
	}
}

func TestCompareTrackedPageCopiesRequiresExactOrderedPageBytes(t *testing.T) {
	fixture := newTrackedCopyFixture(t, true)
	report, err := compareTrackedPageCopies(context.Background(), fixture.planPath, "", trackedCopyScopeAlreadyTracked)
	if err != nil {
		t.Fatal(err)
	}
	if report.Compared != 1 || report.SamePageSequence != 0 || report.SafeDuplicateCopy != 0 || len(report.Items) != 1 || report.Items[0].SafeDuplicateCopy {
		t.Fatalf("tracked-copy report = %+v; want one preserved source with different page bytes", report)
	}
}

func TestCompareAppliedTransferCopiesSelectsOnlyCompletedCanonicalTransfers(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	planDB, err := sql.Open("sqlite", fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`UPDATE transfer_items SET apply_status='applied',apply_error='' WHERE source_path=?`, fixture.sourcePath); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`INSERT INTO transfer_items(source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,status,reason,size_bytes,modified_ns,page_count,apply_status) VALUES(?, '', 'fixture', 'series-1', 'chapter-1-copy', 'Series', ?, 'Chapter 1 copy', 'en', 'already-tracked', 'chapter is already recorded as downloaded',0,0,0,'pending')`, fixture.sourcePath+".tracked", fixture.titleKey); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}

	report, err := compareTrackedPageCopies(context.Background(), fixture.planPath, "", trackedCopyScopeAppliedTransfers)
	if err != nil {
		t.Fatal(err)
	}
	if report.Scope != trackedCopyScopeAppliedTransfers || report.Compared != 1 || report.SamePageSequence != 1 || report.SafeDuplicateCopy != 1 || len(report.Items) != 1 || report.Items[0].SourcePath != fixture.sourcePath {
		t.Fatalf("applied-transfer comparison = %+v; want only the completed canonical transfer with matching ordered pages", report)
	}
}

func TestApplyReviewedTrackedDuplicatesRejectsAppliedTransferReport(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	planDB, err := sql.Open("sqlite", fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`UPDATE transfer_items SET apply_status='applied',apply_error='' WHERE source_path=?`, fixture.sourcePath); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := compareTrackedPageCopies(context.Background(), fixture.planPath, "", trackedCopyScopeAppliedTransfers)
	if err != nil {
		t.Fatal(err)
	}
	reportPath := writeTrackedCopyReport(t, fixture.base, report)
	if _, err := applyReviewedTrackedDuplicates(context.Background(), fixture.planPath, reportPath); err == nil {
		t.Fatal("applied-transfer comparison was accepted by the tracked-copy deletion path")
	}
	if _, err := os.Stat(fixture.sourcePath); err != nil {
		t.Fatalf("applied-transfer source was changed by rejected cleanup: %v", err)
	}
}

func TestListTrackedCopyCandidatesAndCompareOneExactSource(t *testing.T) {
	fixture := newTrackedCopyFixture(t, false)
	secondSource := filepath.Join(fixture.base, "legacy", "Another", "Chapter 2.cbz")
	planDB, err := sql.Open("sqlite", fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`INSERT INTO transfer_items(source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,status,reason,size_bytes,modified_ns,page_count) VALUES(?, '', 'fixture', 'series-2', 'chapter-2', 'Another', 'chapter 2 lang en', 'Chapter 2', 'en', 'already-tracked', 'chapter is already recorded as downloaded',0,0,0)`, secondSource); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	duplicateSource := fixture.sourcePath + ".copy"
	if _, err := planDB.Exec(`INSERT INTO transfer_items(source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,status,reason,size_bytes,modified_ns,page_count) VALUES(?, '', 'fixture', 'series-1', 'chapter-1-copy', 'Series', 'chapter 1 lang en', 'Chapter 1 copy', 'en', 'already-tracked', 'chapter is already recorded as downloaded',0,0,0)`, duplicateSource); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}

	candidates, err := listPendingTrackedCopies(context.Background(), fixture.planPath, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if candidates.TotalSourceGroups != 2 || len(candidates.Items) != 2 || candidates.Items[0].Title != "Another" || candidates.Items[0].SourcePath != secondSource || candidates.Items[1].SourcePath != fixture.sourcePath {
		t.Fatalf("tracked-copy candidates = %+v; want one candidate per 2 source groups, ordered by title", candidates)
	}

	secondPage, err := listPendingTrackedCopies(context.Background(), fixture.planPath, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if secondPage.TotalSourceGroups != 2 || len(secondPage.Items) != 1 || secondPage.Items[0].Title != "Series" || secondPage.Items[0].SourcePath != fixture.sourcePath {
		t.Fatalf("offset tracked-copy candidates = %+v; want the second source group only", secondPage)
	}
	if _, err := listPendingTrackedCopies(context.Background(), fixture.planPath, 1, -1); err == nil || !strings.Contains(err.Error(), "offset must be zero or greater") {
		t.Fatalf("negative tracked-copy offset error = %v; want a clear validation error", err)
	}

	report, err := compareTrackedPageCopies(context.Background(), fixture.planPath, fixture.sourcePath, trackedCopyScopeAlreadyTracked)
	if err != nil {
		t.Fatal(err)
	}
	if report.Compared != 1 || len(report.Items) != 1 || report.Items[0].SourcePath != fixture.sourcePath || !report.Items[0].SamePageSequence {
		t.Fatalf("source-scoped tracked-copy comparison = %+v; want only the exact requested source and matching ordered pages", report)
	}
	missingSource := filepath.Join(fixture.base, "legacy", "Missing", "chapter.cbz")
	if _, err := compareTrackedPageCopies(context.Background(), fixture.planPath, missingSource, trackedCopyScopeAlreadyTracked); err == nil || !strings.Contains(err.Error(), "no pending tracked archive matches") {
		t.Fatalf("missing exact-source comparison error = %v; want missing pending-source error", err)
	}
}

func TestCompareDuplicateTargetGroupsUsesOrderedImagePageBytes(t *testing.T) {
	fixture := newBlockedConflictFixture(t)
	secondSource := filepath.Join(fixture.base, "legacy", "Series", "Chapter 1 copy.cbz")
	thirdSource := filepath.Join(fixture.base, "legacy", "Series", "Chapter 1 alternate.cbz")
	writeTestPageArchive(t, secondSource, []testArchivePage{{name: "0001.jpg", data: []byte("page one")}, {name: "0002.jpg", data: []byte("page two")}})
	writeTestPageArchive(t, thirdSource, []testArchivePage{{name: "001.jpg", data: []byte("different page one")}, {name: "002.jpg", data: []byte("page two")}})

	planDB, err := sql.Open("sqlite", fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`UPDATE transfer_items SET status='blocked-duplicate-target',reason='multiple legacy archives resolve to the same canonical source/chapter path',apply_status='pending',apply_error='' WHERE source_path=?`, fixture.sourcePath); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	for _, sourcePath := range []string{secondSource, thirdSource} {
		info, err := os.Stat(sourcePath)
		if err != nil {
			_ = planDB.Close()
			t.Fatal(err)
		}
		if _, err := planDB.Exec(`INSERT INTO transfer_items(source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,status,reason,size_bytes,modified_ns,page_count) VALUES(?,?,?,?,?,?,?,?,?,'blocked-duplicate-target','multiple legacy archives resolve to the same canonical source/chapter path',?,?,2)`, sourcePath, fixture.targetPath, "fixture", "series-1", "chapter-1", "Series", fixture.titleKey, "Chapter 1", "en", info.Size(), info.ModTime().UnixNano()); err != nil {
			_ = planDB.Close()
			t.Fatal(err)
		}
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}

	report, err := compareDuplicateTargetGroups(context.Background(), fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.Archives != 4 || report.ComparedPairs != 6 || report.SamePageSequencePairs != 3 || report.DifferentPageContentPairs != 3 || report.Groups != 1 || len(report.Items) != 1 {
		t.Fatalf("duplicate-target comparison = archives %d, pairs %d, exact %d, different %d, groups %d; want 4, 6, 3, 3, 1", report.Archives, report.ComparedPairs, report.SamePageSequencePairs, report.DifferentPageContentPairs, report.Groups)
	}
	if report.Items[0].TargetPath != fixture.targetPath || len(report.Items[0].Pairs) != 6 {
		t.Fatalf("duplicate-target group = %+v; want one mapped target with six archive comparisons", report.Items[0])
	}
}

func TestApplyReviewedTrackedDuplicateRemovesExactCopyAndPreservesReadingProgress(t *testing.T) {
	fixture := newTrackedCopyFixture(t, false)
	report, err := compareTrackedPageCopies(context.Background(), fixture.planPath, "", trackedCopyScopeAlreadyTracked)
	if err != nil {
		t.Fatal(err)
	}
	if report.Compared != 1 || report.SamePageSequence != 1 || report.SafeDuplicateCopy != 1 || len(report.Items) != 1 || !report.Items[0].SafeDuplicateCopy {
		t.Fatalf("tracked-copy report = %+v; want one exact page duplicate whose database row points to the canonical target", report)
	}
	reportPath := writeTrackedCopyReport(t, fixture.base, report)

	result, err := applyReviewedTrackedDuplicates(context.Background(), fixture.planPath, reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Selected != 1 || result.Removed != 1 || result.Preserved != 0 || result.Failed != 0 {
		t.Fatalf("tracked-copy cleanup = %+v; want one exact source removed and no failures", result)
	}
	if _, err := os.Lstat(fixture.sourcePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified duplicate source still exists or has an unexpected stat error: %v", err)
	}
	if info, err := os.Lstat(fixture.targetPath); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("canonical archive = %v, err=%v; want preserved regular file", info, err)
	}

	store, err := model.Open(fixture.databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	downloaded, err := store.GetDownloadedChapter(context.Background(), "fixture", "series-1", fixture.titleKey)
	if err != nil || downloaded.Path != fixture.targetPath || downloaded.PageCount != 2 {
		t.Fatalf("canonical download after duplicate cleanup = %+v, err=%v", downloaded, err)
	}
	progress, found, err := store.GetReadingProgress(context.Background(), "fixture", "series-1")
	if err != nil || !found || progress.ChapterID != "chapter-1" || progress.Page != 1 {
		t.Fatalf("reading progress after duplicate cleanup = %+v found=%v err=%v; want unchanged chapter 1 page 1", progress, found, err)
	}
}

func newTrackedCopyFixture(t *testing.T, differentPages bool) blockedConflictFixture {
	t.Helper()
	fixture := newBlockedConflictFixture(t)
	if differentPages {
		writeTestPageArchive(t, fixture.sourcePath, []testArchivePage{{name: "001.jpg", data: []byte("different page one")}, {name: "002.jpg", data: []byte("different page two")}})
	}
	planDB, err := sql.Open("sqlite", fixture.planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planDB.Exec(`UPDATE transfer_items SET target_path='',status='already-tracked',reason='chapter is already recorded as downloaded',size_bytes=0,modified_ns=0,page_count=0,apply_status='pending',apply_error='',content_hash='' WHERE source_path=?`, fixture.sourcePath); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func writeTrackedCopyReport(t *testing.T, base string, report trackedCopyReport) string {
	t.Helper()
	path := filepath.Join(base, "reviewed-tracked-copies.json")
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type blockedConflictFixture struct {
	base, planPath, databasePath, sourcePath, targetPath, titleKey string
}

func newBlockedConflictFixture(t *testing.T) blockedConflictFixture {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	sourceRoot := filepath.Join(base, "legacy")
	targetRoot := filepath.Join(base, "canonical")
	sourcePath := filepath.Join(sourceRoot, "Series", "Chapter 1.cbz")
	targetPath := filepath.Join(targetRoot, "Series", "fixture", "en", "Chapter 1.cbz")
	writeTestPageArchive(t, sourcePath, []testArchivePage{{name: "001.jpg", data: []byte("page one")}, {name: "002.jpg", data: []byte("page two")}})
	writeTestPageArchive(t, targetPath, []testArchivePage{{name: "cover.webp", data: []byte("page one")}, {name: "page.png", data: []byte("page two")}})
	info, err := os.Stat(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	titleKey := domain.ChapterTitleKey("Chapter 1", "en")
	databasePath := filepath.Join(base, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "fixture", ConnectorName: "Fixture", MangaID: "series-1", Title: "Series"}}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "series-1", "chapter-1", "Chapter 1", "en", "available", "", ""); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.ImportExistingArchive(ctx, model.ExistingChapter{Connector: "fixture", MangaID: "series-1", TitleKey: titleKey, Title: "Chapter 1", Path: targetPath, PageCount: 2}, "chapter-1", "en"); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "series-1", "chapter-1", titleKey, "Chapter 1", 1); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	planPath := filepath.Join(base, "transfer-plan.sqlite")
	item := transferItem{sourcePath: sourcePath, targetPath: targetPath, connector: "fixture", mangaID: "series-1", chapterID: "chapter-1", title: "Series", titleKey: titleKey, chapterTitle: "Chapter 1", language: "en", status: "ready", sizeBytes: info.Size(), modifiedNS: info.ModTime().UnixNano(), pageCount: 2}
	summary := planSummary{Database: databasePath, AuditManifest: filepath.Join(base, "audit.sqlite"), SourceRoot: sourceRoot, TargetRoot: targetRoot, Plan: planPath, Archives: 1, Ready: 1, ReadyBytes: info.Size(), StatusCounts: map[string]int{"ready": 1}}
	if err := writePlan(ctx, planPath, summary, []transferItem{item}); err != nil {
		t.Fatal(err)
	}
	sourceHash, err := hashArchive(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	planDB, err := sql.Open("sqlite", planPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateTransferApplyState(ctx, planDB, sourcePath, "blocked", "canonical target already exists with different contents; legacy source preserved", sourceHash, "", false); err != nil {
		_ = planDB.Close()
		t.Fatal(err)
	}
	if err := planDB.Close(); err != nil {
		t.Fatal(err)
	}
	return blockedConflictFixture{base: base, planPath: planPath, databasePath: databasePath, sourcePath: sourcePath, targetPath: targetPath, titleKey: titleKey}
}

func writeConflictComparisonReport(t *testing.T, base string, report transferConflictPageReport) string {
	t.Helper()
	path := filepath.Join(base, "reviewed-conflicts.json")
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type testArchivePage struct {
	name string
	data []byte
}

func writeTestPageArchive(t *testing.T, path string, pages []testArchivePage) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for _, page := range pages {
		entry, err := archive.Create(page.name)
		if err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if _, err := entry.Write(page.data); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRetrySQLiteBusyRetriesTransientLock(t *testing.T) {
	attempts := 0
	err := retrySQLiteBusy(context.Background(), func() error {
		attempts++
		if attempts < 3 {
			return sqliteBusyTestError(5)
		}
		return nil
	})
	if err != nil || attempts != 3 {
		t.Fatalf("busy retry = err %v after %d attempts; want success after 3 attempts", err, attempts)
	}

	attempts = 0
	wantErr := errors.New("non-lock failure")
	err = retrySQLiteBusy(context.Background(), func() error {
		attempts++
		return wantErr
	})
	if !errors.Is(err, wantErr) || attempts != 1 {
		t.Fatalf("non-busy retry = err %v after %d attempts; want original error after 1 attempt", err, attempts)
	}
}

func TestRetrySQLiteBusyOutlastsShortConcurrentWrite(t *testing.T) {
	attempts := 0
	err := retrySQLiteBusy(context.Background(), func() error {
		attempts++
		if attempts <= 4 {
			return sqliteBusyTestError(5)
		}
		return nil
	})
	if err != nil || attempts != 5 {
		t.Fatalf("busy retry = err %v after %d attempts; want success after 5 attempts", err, attempts)
	}
}

func TestReportTransferPlanIncludesBlockedItemReason(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	planPath := filepath.Join(base, "transfer-plan.sqlite")
	sourceRoot := filepath.Join(base, "legacy")
	targetRoot := filepath.Join(base, "canonical")
	item := transferItem{
		sourcePath: filepath.Join(sourceRoot, "Fixture", "Series", "Chapter 1.cbz"),
		targetPath: filepath.Join(targetRoot, "Series", "Fixture", "Chapter 1.cbz"),
		connector:  "fixture",
		mangaID:    "series-1",
		chapterID:  "chapter-1",
		title:      "Series",
		titleKey:   "chapter 1 lang en",
		language:   "en",
		status:     "ready",
		sizeBytes:  123,
	}
	summary := planSummary{Database: filepath.Join(base, "library.sqlite"), AuditManifest: filepath.Join(base, "audit.sqlite"), SourceRoot: sourceRoot, TargetRoot: targetRoot, Plan: planPath, Archives: 1, Ready: 1, ReadyBytes: item.sizeBytes, StatusCounts: map[string]int{"ready": 1}}
	if err := writePlan(ctx, planPath, summary, []transferItem{item}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", planPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateTransferApplyState(ctx, db, item.sourcePath, "blocked", "canonical target changed", "", "", false); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := reportTransferPlan(ctx, planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.Ready != 1 || report.Blocked != 1 || report.Pending != 0 || len(report.FailureSamples) != 1 {
		t.Fatalf("transfer report = %+v; want one blocked item and no pending items", report)
	}
	failure := report.FailureSamples[0]
	if failure.SourcePath != item.sourcePath || failure.TargetPath != item.targetPath || failure.Connector != item.connector || failure.MangaID != item.mangaID || failure.ChapterID != item.chapterID || failure.Title != item.title || failure.TitleKey != item.titleKey || failure.Language != item.language || failure.Status != "blocked" || failure.Error != "canonical target changed" {
		t.Fatalf("reported failure = %+v; want the exact blocked transfer reason", failure)
	}
}

func TestListPendingReadyTransfersReturnsExactRowsInPathOrder(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	planPath := filepath.Join(base, "transfer-plan.sqlite")
	sourceRoot := filepath.Join(base, "legacy")
	targetRoot := filepath.Join(base, "canonical")
	items := []transferItem{
		{sourcePath: filepath.Join(sourceRoot, "z.cbz"), targetPath: filepath.Join(targetRoot, "z.cbz"), connector: "fixture", mangaID: "series-z", chapterID: "chapter-z", title: "Series Z", titleKey: "chapter 2 lang en", chapterTitle: "Chapter 2", language: "en", status: "ready", sizeBytes: 20, pageCount: 2},
		{sourcePath: filepath.Join(sourceRoot, "a.cbz"), targetPath: filepath.Join(targetRoot, "a.cbz"), connector: "fixture", mangaID: "series-a", chapterID: "chapter-a", title: "Series A", titleKey: "chapter 1 lang en", chapterTitle: "Chapter 1", language: "en", status: "ready", sizeBytes: 10, pageCount: 1},
		{sourcePath: filepath.Join(sourceRoot, "m.cbz"), targetPath: filepath.Join(targetRoot, "m.cbz"), connector: "fixture", mangaID: "series-m", chapterID: "chapter-m", title: "Series M", titleKey: "chapter 3 lang en", chapterTitle: "Chapter 3", language: "en", status: "ready", sizeBytes: 30, pageCount: 3},
	}
	summary := planSummary{Database: filepath.Join(base, "library.sqlite"), AuditManifest: filepath.Join(base, "audit.sqlite"), SourceRoot: sourceRoot, TargetRoot: targetRoot, Plan: planPath, Archives: len(items), Ready: len(items), ReadyBytes: 60, StatusCounts: map[string]int{"ready": len(items)}}
	if err := writePlan(ctx, planPath, summary, items); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", planPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE transfer_items SET apply_status='applied' WHERE source_path=?`, items[0].sourcePath); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	report, err := listPendingReadyTransfers(ctx, planPath)
	if err != nil {
		t.Fatal(err)
	}
	if report.Count != 2 || report.Bytes != items[1].sizeBytes+items[2].sizeBytes || len(report.Items) != 2 {
		t.Fatalf("pending ready report = %+v; want two pending ready rows", report)
	}
	got := report.Items[0]
	if got.SourcePath != items[1].sourcePath || got.TargetPath != items[1].targetPath || got.Connector != items[1].connector || got.MangaID != items[1].mangaID || got.ChapterID != items[1].chapterID || got.Title != items[1].title || got.TitleKey != items[1].titleKey || got.ChapterTitle != items[1].chapterTitle || got.Language != items[1].language || got.SizeBytes != items[1].sizeBytes || got.PageCount != items[1].pageCount || got.ApplyStatus != "pending" {
		t.Fatalf("listed ready item = %+v; want exact pending plan row %+v", got, items[1])
	}
	if report.Items[1].SourcePath != items[2].sourcePath {
		t.Fatalf("listed pending ready source order = %q, %q; want %q, %q", report.Items[0].SourcePath, report.Items[1].SourcePath, items[1].sourcePath, items[2].sourcePath)
	}
}

func TestNormalizedArchiveExtension(t *testing.T) {
	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{input: ".cbz", want: ".cbz", ok: true},
		{input: ".CBZ", want: ".cbz", ok: true},
		{input: ".zip", want: ".cbz", ok: true},
		{input: ".cbr", want: ".cbr", ok: true},
		{input: ".rar", want: ".cbr", ok: true},
		{input: ".7z", ok: false},
		{input: ".pdf", ok: false},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			got, ok := normalizedArchiveExtension(test.input)
			if got != test.want || ok != test.ok {
				t.Fatalf("normalizedArchiveExtension(%q) = (%q, %v), want (%q, %v)", test.input, got, ok, test.want, test.ok)
			}
		})
	}
}

func TestCanonicalArchiveTargetUsesCanonicalSourceAndChapterName(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Manga")
	got, err := canonicalArchiveTarget(root, "The Title", "fixture", "series-1", "en", "Vol. 1 / Chapter 2", ".zip")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(domain.CanonicalTitleSourceDirectory(root, "The Title", "fixture", "series-1", "en"), "Vol. 1  Chapter 2.cbz")
	if got != want {
		t.Fatalf("canonical archive target = %q, want %q", got, want)
	}
}

func TestBuildTransferPlanSelectsOnlyVerifiedUntrackedCBZ(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	sourceRoot := filepath.Join(base, "legacy")
	targetRoot := filepath.Join(base, "canonical")
	if err := os.MkdirAll(filepath.Join(sourceRoot, "Fixture", "Series"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(targetRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(base, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "fixture", ConnectorName: "Fixture", MangaID: "series-1", Title: "Series"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "series-1", "chapter-1", "Chapter 1", "en", "queued", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "series-1", "chapter-2", "Chapter 2", "en", "available", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "series-1", []model.CachedChapter{{ID: "chapter-3", Title: "Chapter 3", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture", "series-1", "chapter-2", domain.ChapterTitleKey("Chapter 2", "en"), "Chapter 2", 7); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	chapterOne := filepath.Join(sourceRoot, "Fixture", "Series", "Chapter 1.cbz")
	writeTestCBZ(t, chapterOne)
	chapterThree := filepath.Join(sourceRoot, "Fixture", "Series", "Chapter 3.cbz")
	writeTestCBZ(t, chapterThree)
	chapterFour := filepath.Join(sourceRoot, "Fixture", "Series", "Chapter 4.cbz")
	writeTestCBZ(t, chapterFour)
	chapterTwo := filepath.Join(sourceRoot, "Fixture", "Series", "Chapter 2.rar")
	if err := os.WriteFile(chapterTwo, []byte("not inspected as a RAR"), 0o600); err != nil {
		t.Fatal(err)
	}

	auditPath := filepath.Join(base, "audit.sqlite")
	manifest, err := sql.Open("sqlite", auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Exec(`CREATE TABLE audit_meta(id INTEGER PRIMARY KEY,database_path TEXT NOT NULL,source_root TEXT NOT NULL,state TEXT NOT NULL);
CREATE TABLE archives(source_path TEXT PRIMARY KEY,connector TEXT NOT NULL,manga_id TEXT NOT NULL,title TEXT NOT NULL,status TEXT NOT NULL,title_id TEXT NOT NULL,directory_name TEXT NOT NULL,extension TEXT NOT NULL,size_bytes INTEGER NOT NULL,modified_ns INTEGER NOT NULL);`); err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Exec(`INSERT INTO audit_meta(id,database_path,source_root,state) VALUES(1,?,?,?)`, databasePath, sourceRoot, "complete"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{chapterOne, chapterTwo, chapterThree} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(sourceRoot, path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := manifest.Exec(`INSERT INTO archives(source_path,connector,manga_id,title,status,title_id,directory_name,extension,size_bytes,modified_ns) VALUES(?,?,?,?,?,?,?,?,?,?)`, filepath.ToSlash(rel), "fixture", "series-1", "Series", "matched", "title-1", "Series", filepath.Ext(path), info.Size(), info.ModTime().UnixNano()); err != nil {
			t.Fatal(err)
		}
	}
	chapterFourInfo, err := os.Stat(chapterFour)
	if err != nil {
		t.Fatal(err)
	}
	chapterFourRelative, err := filepath.Rel(sourceRoot, chapterFour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Exec(`INSERT INTO archives(source_path,connector,manga_id,title,status,title_id,directory_name,extension,size_bytes,modified_ns) VALUES(?,?,?,?,?,?,?,?,?,?)`, filepath.ToSlash(chapterFourRelative), "fixture", "series-1", "Series", "matched", "title-other", "Series", filepath.Ext(chapterFour), chapterFourInfo.Size(), chapterFourInfo.ModTime().UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := manifest.Close(); err != nil {
		t.Fatal(err)
	}

	before, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(base, "transfer-plan.sqlite")
	result, err := buildTransferPlan(ctx, databasePath, auditPath, targetRoot, planPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Ready != 2 || result.StatusCounts["blocked-reader-format"] != 1 || result.AlreadyTracked != 0 {
		t.Fatalf("transfer plan summary = %+v; want two ready CBZs including the cached-only chapter, one unsupported RAR, and no tracked rows", result)
	}
	plan, err := openReadOnly(planPath)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	var status, source, target, chapterID string
	if err := plan.QueryRow(`SELECT status,source_path,target_path,chapter_id FROM transfer_items WHERE status='ready'`).Scan(&status, &source, &target, &chapterID); err != nil {
		t.Fatal(err)
	}
	wantTarget := filepath.Join(domain.CanonicalTitleSourceDirectory(targetRoot, "Series", "fixture", "series-1", "en"), "Chapter 1.cbz")
	if source != chapterOne || target != wantTarget || chapterID != "chapter-1" {
		t.Fatalf("ready transfer = source %q target %q chapter %q; want source %q target %q chapter %q", source, target, chapterID, chapterOne, wantTarget, "chapter-1")
	}
	var pages int
	if err := plan.QueryRow(`SELECT page_count FROM transfer_items WHERE status='ready'`).Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if pages != 1 {
		t.Fatalf("planned page count = %d; want 1", pages)
	}
	if result.ReadyBytes <= 0 {
		t.Fatalf("planned ready archive bytes = %d; want a positive size", result.ReadyBytes)
	}
	excludedPlanPath := filepath.Join(base, "transfer-plan-with-reviewed-exclusion.sqlite")
	excludedResult, err := buildTransferPlan(ctx, databasePath, auditPath, targetRoot, excludedPlanPath, chapterThree)
	if err != nil {
		t.Fatal(err)
	}
	if excludedResult.Ready != 1 || excludedResult.Excluded != 1 || excludedResult.StatusCounts["blocked-reader-format"] != 1 {
		t.Fatalf("plan with one exact reviewed exclusion = %+v; want one ready, one excluded, and one unsupported archive", excludedResult)
	}
	excludedPlan, err := openReadOnly(excludedPlanPath)
	if err != nil {
		t.Fatal(err)
	}
	var excludedStatus, excludedReason string
	if err := excludedPlan.QueryRow(`SELECT status,reason FROM transfer_items WHERE source_path=?`, chapterThree).Scan(&excludedStatus, &excludedReason); err != nil {
		_ = excludedPlan.Close()
		t.Fatal(err)
	}
	if excludedStatus != "excluded-for-review" || excludedReason == "" {
		_ = excludedPlan.Close()
		t.Fatalf("excluded chapter status/reason = %q / %q; want a durable reviewed-exclusion marker", excludedStatus, excludedReason)
	}
	var readyAfterExclusion int
	if err := excludedPlan.QueryRow(`SELECT count(*) FROM transfer_items WHERE status='ready'`).Scan(&readyAfterExclusion); err != nil {
		_ = excludedPlan.Close()
		t.Fatal(err)
	}
	if err := excludedPlan.Close(); err != nil {
		t.Fatal(err)
	}
	if readyAfterExclusion != 1 {
		t.Fatalf("ready rows after exact exclusion = %d; want 1", readyAfterExclusion)
	}
	titleScopedPlanPath := filepath.Join(base, "transfer-plan-title-scoped.sqlite")
	titleScopedResult, err := buildTransferPlanFiltered(ctx, databasePath, auditPath, targetRoot, titleScopedPlanPath, "", "title-1")
	if err != nil {
		t.Fatal(err)
	}
	if titleScopedResult.CanonicalTitleID != "title-1" || titleScopedResult.Archives != 3 || titleScopedResult.Ready != 2 || titleScopedResult.StatusCounts["blocked-reader-format"] != 1 || titleScopedResult.StatusCounts["no-cached-chapter"] != 0 {
		t.Fatalf("title-scoped plan summary = %+v; want only the three title-1 archives", titleScopedResult)
	}
	titleScopedPlan, err := openReadOnly(titleScopedPlanPath)
	if err != nil {
		t.Fatal(err)
	}
	var titleScopedItems, unrelatedItems int
	if err := titleScopedPlan.QueryRow(`SELECT count(*) FROM transfer_items`).Scan(&titleScopedItems); err != nil {
		_ = titleScopedPlan.Close()
		t.Fatal(err)
	}
	if err := titleScopedPlan.QueryRow(`SELECT count(*) FROM transfer_items WHERE source_path=?`, chapterFour).Scan(&unrelatedItems); err != nil {
		_ = titleScopedPlan.Close()
		t.Fatal(err)
	}
	if err := titleScopedPlan.Close(); err != nil {
		t.Fatal(err)
	}
	if titleScopedItems != 3 || unrelatedItems != 0 {
		t.Fatalf("title-scoped plan rows = %d, unrelated rows = %d; want 3 and 0", titleScopedItems, unrelatedItems)
	}
	if _, err := buildTransferPlanFiltered(ctx, databasePath, auditPath, targetRoot, filepath.Join(base, "transfer-plan-missing-title.sqlite"), "", "missing-title"); err == nil {
		t.Fatal("title-scoped transfer plan accepted a canonical title ID absent from the audit manifest")
	}
	_, err = buildTransferPlan(ctx, databasePath, auditPath, targetRoot, filepath.Join(base, "transfer-plan-invalid-exclusion.sqlite"), filepath.Join(sourceRoot, "not-in-audit.cbz"))
	if err == nil {
		t.Fatal("transfer plan accepted an exclusion path absent from the reviewed audit manifest")
	}
	after, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("transfer planning changed the library database")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("transfer planning created target archive: stat error %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	temp := transferTempPath(chapterOne, target)
	if err := os.WriteFile(temp, []byte("interrupted partial archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	contentHash, err := hashArchive(chapterOne)
	if err != nil {
		t.Fatal(err)
	}
	applyPlanDB, err := sql.Open("sqlite", planPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateTransferApplyState(ctx, applyPlanDB, chapterOne, "copying", "", contentHash, temp, false); err != nil {
		_ = applyPlanDB.Close()
		t.Fatal(err)
	}
	if err := applyPlanDB.Close(); err != nil {
		t.Fatal(err)
	}

	apply, err := applyTransferPlan(ctx, databasePath, planPath, targetRoot, 0)
	if err != nil {
		t.Fatal(err)
	}
	if apply.Applied != 2 || apply.Pending != 0 || apply.Blocked != 0 {
		t.Fatalf("archive apply summary = %+v; want both the state-row and cached-only chapter applied with no pending or blocked items", apply)
	}
	if _, err := os.Stat(chapterOne); !os.IsNotExist(err) {
		t.Fatalf("verified source archive was not moved: stat error %v", err)
	}
	if _, err := os.Lstat(temp); !os.IsNotExist(err) {
		t.Fatalf("resumable transfer temp was not removed: stat error %v", err)
	}
	if pages, err := domain.CountCBZPages(target); err != nil || pages != 1 {
		t.Fatalf("moved target pages = %d, err=%v; want one verified image", pages, err)
	}
	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	downloaded, err := store.GetDownloadedChapter(ctx, "fixture", "series-1", domain.ChapterTitleKey("Chapter 1", "en"))
	if err != nil {
		t.Fatal(err)
	}
	if downloaded.Path != target || downloaded.PageCount != 1 {
		t.Fatalf("imported chapter = %+v; want canonical path %q and one page", downloaded, target)
	}
	chapterThreeTarget := filepath.Join(domain.CanonicalTitleSourceDirectory(targetRoot, "Series", "fixture", "series-1", "en"), "Chapter 3.cbz")
	if downloaded, err := store.GetDownloadedChapter(ctx, "fixture", "series-1", domain.ChapterTitleKey("Chapter 3", "en")); err != nil || downloaded.Path != chapterThreeTarget {
		t.Fatalf("cached-only chapter import = %+v, err=%v; want chapter 3 at %q", downloaded, err, chapterThreeTarget)
	}
	state, path, found, err := store.ChapterState(ctx, "fixture", "series-1", "chapter-1", "en")
	if err != nil || !found || state != "downloaded" || path != target {
		t.Fatalf("chapter state = %q %q found=%v err=%v; want downloaded at the canonical path", state, path, found, err)
	}
	progress, found, err := store.GetReadingProgress(ctx, "fixture", "series-1")
	if err != nil || !found || progress.ChapterID != "chapter-2" || progress.Page != 7 {
		t.Fatalf("reading progress = %+v found=%v err=%v; archive import must preserve existing reading progress", progress, found, err)
	}
}

func writeTestCBZ(t *testing.T, path string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	entry, err := archive.Create("001.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("page")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
