package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
)

func TestApplyReviewedPlanReplacesBrokenArchiveAndKeepsRollbackCopy(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "alternate", "Chapter 1.cbz")
	target := filepath.Join(root, "original", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	writeRepairTestArchive(t, source, "001.jpg", "002.png")
	original := []byte("not a CBZ archive")
	if err := os.WriteFile(target, original, 0o600); err != nil {
		t.Fatal(err)
	}

	plan, err := reviewRepairPlan(root, repairPlan{Items: []repairItem{{Source: source, Target: target, ExpectedPages: 2}}})
	if err != nil {
		t.Fatalf("review repair plan: %v", err)
	}
	backupDir := filepath.Join(t.TempDir(), "backups")
	report, err := applyReviewedPlan(root, backupDir, plan)
	if err != nil {
		t.Fatalf("apply repair plan: %v", err)
	}
	if report.Replaced != 1 || len(report.Items) != 1 || report.Items[0].Backup == "" {
		t.Fatalf("repair report = %+v; want one replacement with rollback path", report)
	}
	pageCount, err := domain.CountCBZPages(target)
	if err != nil || pageCount != 2 {
		t.Fatalf("repaired page count = %d, err %v; want 2 pages", pageCount, err)
	}
	backup, err := os.ReadFile(report.Items[0].Backup)
	if err != nil {
		t.Fatalf("read rollback copy: %v", err)
	}
	if !bytes.Equal(backup, original) {
		t.Fatal("rollback copy does not contain the original corrupt archive")
	}
	sourceBytes, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	targetBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(targetBytes, sourceBytes) {
		t.Fatal("repaired archive does not match the verified source")
	}
}

func TestReviewRepairPlanRejectsHealthyOrOutOfRootTargets(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.cbz")
	target := filepath.Join(root, "target.cbz")
	writeRepairTestArchive(t, source, "001.jpg")
	writeRepairTestArchive(t, target, "001.jpg")
	if _, err := reviewRepairPlan(root, repairPlan{Items: []repairItem{{Source: source, Target: target, ExpectedPages: 1}}}); err == nil {
		t.Fatal("healthy target should be rejected")
	}
	if _, err := reviewRepairPlan(root, repairPlan{Items: []repairItem{{Source: source, Target: filepath.Join(t.TempDir(), "outside.cbz"), ExpectedPages: 1}}}); err == nil {
		t.Fatal("target outside the library root should be rejected")
	}
}

func writeRepairTestArchive(t *testing.T, path string, entries ...string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for _, name := range entries {
		writer, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte("fixture image data")); err != nil {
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
