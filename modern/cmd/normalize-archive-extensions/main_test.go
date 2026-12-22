package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildPlanSelectsOnlyZIPAndRARUnderMixedFolders(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "_mixed", "Series", "Chapter 1.zip"), "zip bytes")
	writeFixture(t, filepath.Join(root, "MixSource", "Series", "Volume 1.rar"), "rar bytes")
	writeFixture(t, filepath.Join(root, "MixSource", "Series", "already.cbr"), "cbr bytes")
	writeFixture(t, filepath.Join(root, "MixSource", "Series", "other.7z"), "7z bytes")
	writeFixture(t, filepath.Join(root, "MangaDex", "Series", "Chapter 2.zip"), "out of scope")
	writeFixture(t, filepath.Join(root, "MixSource", "Series", "Volume 1.cbr"), "collision")

	p, err := buildPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 2 {
		t.Fatalf("plan items = %d, want 2", len(p.Items))
	}
	for _, candidate := range p.Items {
		switch filepath.Ext(candidate.Source) {
		case ".zip":
			if candidate.State != "planned" || filepath.Ext(candidate.Target) != ".cbz" {
				t.Fatalf("ZIP plan item = %+v", candidate)
			}
		case ".rar":
			if candidate.State != "blocked" || !strings.Contains(candidate.Reason, "already exists") || filepath.Ext(candidate.Target) != ".cbr" {
				t.Fatalf("RAR collision plan item = %+v", candidate)
			}
		}
	}
}

func TestVerifyApplyAndRollbackPreserveBytes(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "_mixed", "Series", "Chapter 1.zip")
	content := []byte("unchanged archive bytes")
	writeFixture(t, source, string(content))
	p, err := buildPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 {
		t.Fatalf("plan items = %d, want 1", len(p.Items))
	}
	if err := verifyItem(root, &p.Items[0], func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	p.Items[0].State = "verified"
	if err := applyItem(root, &p.Items[0]); err != nil {
		t.Fatal(err)
	}
	p.Items[0].State = "renamed"
	if got, err := os.ReadFile(p.Items[0].Target); err != nil || string(got) != string(content) {
		t.Fatalf("renamed bytes = %q, err = %v", got, err)
	}
	if err := rollbackItem(root, &p.Items[0]); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(source); err != nil || string(got) != string(content) {
		t.Fatalf("restored bytes = %q, err = %v", got, err)
	}
}

func TestVerifyRejectsChangedSource(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "MixSource", "Series", "Chapter 1.rar")
	writeFixture(t, source, "before")
	p, err := buildPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = verifyItem(root, &p.Items[0], func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("verify changed source error = %v", err)
	}
}

func TestVerifyUsesUnrarForRAR(t *testing.T) {
	sevenZipCalls := 0
	unrarCalls := 0
	err := verifyArchiveByType("/mixed/title.rar", func(string) error {
		sevenZipCalls++
		return nil
	}, func(string) error {
		unrarCalls++
		return nil
	})
	if err != nil {
		t.Fatalf("RAR fallback error = %v", err)
	}
	if sevenZipCalls != 0 || unrarCalls != 1 {
		t.Fatalf("7z/unrar calls = %d/%d, want 0/1", sevenZipCalls, unrarCalls)
	}
}

func TestVerifyUsesSevenZipForZIP(t *testing.T) {
	sevenZipCalls := 0
	unrarCalls := 0
	err := verifyArchiveByType("/mixed/title.zip", func(string) error {
		sevenZipCalls++
		return nil
	}, func(string) error {
		unrarCalls++
		return os.ErrInvalid
	})
	if err != nil {
		t.Fatalf("ZIP verifier error = %v", err)
	}
	if sevenZipCalls != 1 || unrarCalls != 0 {
		t.Fatalf("7z/unrar calls = %d/%d, want 1/0", sevenZipCalls, unrarCalls)
	}
}

func writeFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}
