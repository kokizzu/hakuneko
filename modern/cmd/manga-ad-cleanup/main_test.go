package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRewriteArchiveRemovesOnlyHashBoundAdEntries(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	first := []byte("first manga page")
	ad := []byte("confirmed ad image bytes")
	last := []byte("last manga page")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"001.jpg", first}, {"banner.gif", ad}, {"002.jpg", last}})
	copyPath := filepath.Join(root, "_ads", "banner.gif")
	if err := os.MkdirAll(filepath.Dir(copyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, ad, 0o600); err != nil {
		t.Fatal(err)
	}
	archiveHash := cleanupFileSHA256(t, archivePath)
	adHash := cleanupBytesSHA256(ad)
	item := archivePlanItem{
		ArchivePath:   archivePath,
		ArchiveSHA256: archiveHash,
		Matches:       []removalEntry{{Index: 1, Name: "banner.gif", CRC32: crc32.ChecksumIEEE(ad), Size: int64(len(ad)), SHA256: adHash, CopyPath: "banner.gif"}},
	}

	result, err := rewriteArchiveWithoutAds(root, item)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(result.TempPath) })
	if result.PageCount != 2 {
		t.Fatalf("retained page count = %d, want 2", result.PageCount)
	}
	if result.RemovedCount != 1 {
		t.Fatalf("removed entries = %d, want 1", result.RemovedCount)
	}
	if result.ArchiveSHA256 == "" || result.ArchiveSHA256 == archiveHash {
		t.Fatalf("rewritten archive hash = %q, original %q", result.ArchiveSHA256, archiveHash)
	}
	archive, err := zip.OpenReader(result.TempPath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if len(archive.File) != 2 || archive.File[0].Name != "001.jpg" || archive.File[1].Name != "002.jpg" {
		t.Fatalf("rewritten entries = %#v", archive.File)
	}
	for i, want := range [][]byte{first, last} {
		reader, err := archive.File[i].Open()
		if err != nil {
			t.Fatal(err)
		}
		got, readErr := io.ReadAll(reader)
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("entry %s content mismatch: read=%v close=%v", archive.File[i].Name, readErr, closeErr)
		}
	}
}

func TestVerifyAppliedArchiveChecksOutputAndPreservedRestoreImage(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	first := []byte("first manga page")
	ad := []byte("confirmed ad image bytes")
	last := []byte("last manga page")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"001.jpg", first}, {"banner.gif", ad}, {"002.jpg", last}})
	if err := os.MkdirAll(filepath.Join(root, "_ads"), 0o700); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(root, "_ads", "banner.gif")
	if err := os.WriteFile(copyPath, ad, 0o600); err != nil {
		t.Fatal(err)
	}
	item := archivePlanItem{
		ArchivePath: archivePath, ArchiveSHA256: cleanupFileSHA256(t, archivePath),
		Matches: []removalEntry{{Index: 1, Name: "banner.gif", CRC32: crc32.ChecksumIEEE(ad), Size: int64(len(ad)), SHA256: cleanupBytesSHA256(ad), CopyPath: "banner.gif"}},
	}
	result, err := rewriteArchiveWithoutAds(root, item)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(result.TempPath, archivePath); err != nil {
		t.Fatal(err)
	}
	item.State = "applied"
	item.AfterArchiveSHA256 = result.ArchiveSHA256
	item.AfterArchiveBytes = result.ArchiveBytes
	item.AfterPageCount = result.PageCount
	item.Matches = result.RemovedEntries
	if err := verifyAppliedArchive(root, item); err != nil {
		t.Fatalf("verify cleaned archive: %v", err)
	}

	file, err := os.OpenFile(archivePath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("changed")); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := verifyAppliedArchive(root, item); err == nil {
		t.Fatal("verification accepted a changed cleaned archive")
	}
}

func TestRewriteArchiveRefusesChangedAdEntryWithoutWriting(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"banner.gif", []byte("changed ad bytes")}})
	ad := []byte("confirmed ad image bytes")
	if err := os.MkdirAll(filepath.Join(root, "_ads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "_ads", "banner.gif"), ad, 0o600); err != nil {
		t.Fatal(err)
	}
	originalHash := cleanupFileSHA256(t, archivePath)
	_, err := rewriteArchiveWithoutAds(root, archivePlanItem{
		ArchivePath:   archivePath,
		ArchiveSHA256: originalHash,
		Matches:       []removalEntry{{Index: 0, Name: "banner.gif", CRC32: crc32.ChecksumIEEE(ad), Size: int64(len(ad)), SHA256: cleanupBytesSHA256(ad), CopyPath: "banner.gif"}},
	})
	if err == nil {
		t.Fatal("rewrite accepted an entry whose bytes differ from the reviewed ad signature")
	}
	if got := cleanupFileSHA256(t, archivePath); got != originalHash {
		t.Fatalf("source archive changed on rejected rewrite: got %s, want %s", got, originalHash)
	}
}

func TestRewriteArchiveRefusesChangedArchiveHash(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"001.jpg", []byte("page")}})
	_, err := rewriteArchiveWithoutAds(root, archivePlanItem{ArchivePath: archivePath, ArchiveSHA256: "stale", Matches: []removalEntry{{Index: 0}}})
	if err == nil {
		t.Fatal("rewrite accepted an archive that differs from the reviewed hash")
	}
}

func TestRewriteArchiveWithRestoredAdsInsertsOriginalImageAtRecordedPosition(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	first := []byte("first manga page")
	ad := []byte("confirmed ad image bytes")
	last := []byte("last manga page")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"001.jpg", first}, {"002.jpg", last}})
	if err := os.MkdirAll(filepath.Join(root, "_ads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "_ads", "banner.gif"), ad, 0o600); err != nil {
		t.Fatal(err)
	}
	record := model.AdImageRemovedPage{
		ArchiveSHA256: "original", ArchiveAfterSHA256: cleanupFileSHA256(t, archivePath),
		EntryName: "banner.gif", EntryIndex: 1, EntryCRC32: crc32.ChecksumIEEE(ad),
		EntryMetadata: model.AdImageEntryMetadata{Method: zip.Deflate},
		ImageSHA256:   cleanupBytesSHA256(ad), CopyPath: "banner.gif",
	}

	result, err := rewriteArchiveWithRestoredAds(root, archivePath, []model.AdImageRemovedPage{record})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(result.TempPath) })
	if result.PageCount != 3 {
		t.Fatalf("restored page count = %d, want 3", result.PageCount)
	}
	archive, err := zip.OpenReader(result.TempPath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	wantNames := []string{"001.jpg", "banner.gif", "002.jpg"}
	if len(archive.File) != len(wantNames) {
		t.Fatalf("restored entry count = %d, want %d", len(archive.File), len(wantNames))
	}
	for index, wantName := range wantNames {
		if archive.File[index].Name != wantName {
			t.Fatalf("restored entry %d = %q, want %q", index, archive.File[index].Name, wantName)
		}
	}
	reader, err := archive.File[1].Open()
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(got, ad) {
		t.Fatalf("restored ad content mismatch: read=%v close=%v", readErr, closeErr)
	}
}

func writeCleanupArchive(t *testing.T, path string, entries []struct {
	name string
	data []byte
}) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for _, entry := range entries {
		destination, err := writer.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := destination.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func cleanupBytesSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func cleanupFileSHA256(t *testing.T, path string) string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return cleanupBytesSHA256(contents)
}
