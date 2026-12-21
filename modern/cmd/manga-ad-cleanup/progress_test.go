package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanupProgressResumesStagedAndAppliedArchives(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cleanup-progress.sqlite")
	plan := cleanupPlan{
		Root:            filepath.Join(t.TempDir(), "manga"),
		InventorySHA256: "inventory-hash",
		GeneratedAt:     time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC),
		Items: []archivePlanItem{{
			ArchivePath: filepath.Join(t.TempDir(), "chapter.cbz"),
		}},
	}
	item := &plan.Items[0]
	item.State = "staged"
	item.AfterArchiveSHA256 = strings.Repeat("a", 64)
	item.AfterArchiveBytes = 1234
	item.StagedPath = filepath.Join(filepath.Dir(item.ArchivePath), ".hakuneko-ad-cleanup-stage.tmp")

	progress, err := openCleanupProgress(path, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := progress.put(*item); err != nil {
		t.Fatal(err)
	}
	if err := progress.close(); err != nil {
		t.Fatal(err)
	}

	resumed := plan
	resumed.Items = []archivePlanItem{{ArchivePath: item.ArchivePath}}
	progress, err = openCleanupProgress(path, resumed)
	if err != nil {
		t.Fatal(err)
	}
	if err := progress.loadPlan(&resumed); err != nil {
		t.Fatal(err)
	}
	if got := resumed.Items[0]; got.State != "staged" || got.AfterArchiveSHA256 != item.AfterArchiveSHA256 || got.AfterArchiveBytes != 1234 || got.StagedPath != item.StagedPath {
		t.Fatalf("resumed staged item = %#v", got)
	}
	resumed.Items[0].State = "applied"
	if err := progress.put(resumed.Items[0]); err != nil {
		t.Fatal(err)
	}
	if err := progress.close(); err != nil {
		t.Fatal(err)
	}

	progress, err = openCleanupProgress(path, resumed)
	if err != nil {
		t.Fatal(err)
	}
	defer progress.close()
	final := resumed
	final.Items[0].State = "pending"
	if err := progress.loadPlan(&final); err != nil {
		t.Fatal(err)
	}
	if got := final.Items[0]; got.State != "applied" || got.AfterArchiveSHA256 != item.AfterArchiveSHA256 || got.AfterArchiveBytes != 1234 {
		t.Fatalf("resumed applied item = %#v", got)
	}
}

func TestCleanupProgressRejectsPlanIdentityMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cleanup-progress.sqlite")
	plan := cleanupPlan{
		Root:            filepath.Join(t.TempDir(), "manga-a"),
		InventorySHA256: "inventory-a",
		GeneratedAt:     time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC),
	}
	progress, err := openCleanupProgress(path, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := progress.close(); err != nil {
		t.Fatal(err)
	}
	plan.Root = filepath.Join(t.TempDir(), "manga-b")
	if _, err := openCleanupProgress(path, plan); err == nil {
		t.Fatal("opening progress database for a different root succeeded")
	}
}
