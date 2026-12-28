package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadVisualReviewEvidenceKeepsAmbiguousHashOutOfConfirmedSet(t *testing.T) {
	directory := t.TempDir()
	confirmedA := strings.Repeat("a", 64)
	confirmedB := strings.Repeat("b", 64)
	ambiguous := strings.Repeat("c", 64)
	content := "# review\n| SHA-256 | result |\n|---|---|\n" +
		"| `" + confirmedA + "` | Confirmed promotional page |\n" +
		"| `" + confirmedB + "` | Confirmed scanlation promotion |\n" +
		"| `" + ambiguous + "` | Ambiguous for the requested ad classification; preserve. |\n"
	if err := os.WriteFile(filepath.Join(directory, "visual-review-batch-01-20261228.md"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	reviews, files, err := readVisualReviewEvidence(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].CandidateRows != 3 || files[0].ConfirmedRows != 2 || files[0].AmbiguousRows != 1 {
		t.Fatalf("evidence summary = %#v", files)
	}
	if err := validateVisualReviewScope(2, 1, 0, 2, 1); err != nil {
		t.Fatalf("valid review scope rejected: %v", err)
	}
	if err := validateVisualReviewScope(3, 0, 0, 2, 1); err == nil {
		t.Fatal("mismatched review scope was accepted")
	}
	confirmed := make(map[string]bool)
	for _, review := range reviews {
		if review.Decision == "confirmed-ad" {
			confirmed[review.SHA256] = true
		}
	}
	if !confirmed[confirmedA] || !confirmed[confirmedB] || confirmed[ambiguous] {
		t.Fatalf("confirmed selection = %#v", confirmed)
	}
}

func TestVerifyInventoryImageEntryBindsBytesToReviewedHash(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	contents := []byte("reviewed promotion page bytes")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"0001.jpg", contents}})
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	entry := archive.File[0]
	match := removalEntry{Size: int64(len(contents)), SHA256: cleanupBytesSHA256(contents)}
	if err := verifyInventoryImageEntry(entry, match); err != nil {
		t.Fatalf("valid image hash rejected: %v", err)
	}
	match.SHA256 = strings.Repeat("0", 64)
	if err := verifyInventoryImageEntry(entry, match); err == nil {
		t.Fatal("mismatched image hash was accepted")
	}
}

func TestReviewedVariantCopyPathUsesContentFormat(t *testing.T) {
	hash := strings.Repeat("d", 64)
	if got := reviewedVariantCopyPath(hash, "jpeg"); got != "sha256-"+hash+".jpg" {
		t.Fatalf("jpeg copy path = %q", got)
	}
	if got := reviewedVariantCopyPath(hash, "webp"); got != "sha256-"+hash+".webp" {
		t.Fatalf("webp copy path = %q", got)
	}
}

func TestAddReviewedVariantOccurrenceMergesMissingFormatMetadata(t *testing.T) {
	occurrences := make(map[string]inventoryMatchDoc)
	base := inventoryMatchDoc{
		ArchivePath: "title/chapter.cbz", ArchiveSize: 10, ArchiveModTimeNS: 2, EntryIndex: 0,
		EntryName: "0001.png", EntryCRC32: 12, EntrySize: 5, SHA256: strings.Repeat("e", 64),
	}
	if err := addReviewedVariantOccurrence(occurrences, base); err != nil {
		t.Fatal(err)
	}
	richer := base
	richer.Format = "png"
	if err := addReviewedVariantOccurrence(occurrences, richer); err != nil {
		t.Fatal(err)
	}
	if len(occurrences) != 1 || reviewedVariantFormat(occurrences["title/chapter.cbz\x000"]) != "png" {
		t.Fatalf("deduplicated occurrence = %#v", occurrences)
	}
	conflicting := richer
	conflicting.Format = "jpeg"
	if err := addReviewedVariantOccurrence(occurrences, conflicting); err == nil {
		t.Fatal("conflicting image format was accepted")
	}
}
