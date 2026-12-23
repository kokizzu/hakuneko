package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

func TestValidateBlockedArchiveAcceptsOnlyAdPagesAndRejectsChangedPlan(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "title", "chapter.cbz")
	ad := []byte("confirmed ad image bytes")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "_ads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "_ads", "banner.gif"), ad, 0o600); err != nil {
		t.Fatal(err)
	}
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"01.png", ad}, {"02.png", ad}})
	info, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	adHash := cleanupBytesSHA256(ad)
	block := blockedArchiveItem{
		ArchivePath: archivePath, ArchiveSHA256: cleanupFileSHA256(t, archivePath), ArchiveBytes: info.Size(), ArchiveModTimeNS: info.ModTime().UnixNano(),
		BeforePageCount: 2, Reason: blockedNoPagesReason,
		Matches: []removalEntry{
			{Index: 0, Name: "01.png", CRC32: crc32.ChecksumIEEE(ad), Size: int64(len(ad)), SHA256: adHash, CopyPath: "banner.gif"},
			{Index: 1, Name: "02.png", CRC32: crc32.ChecksumIEEE(ad), Size: int64(len(ad)), SHA256: adHash, CopyPath: "banner.gif"},
		},
	}
	adsByHash := map[string]model.AdImageSignature{adHash: {SHA256: adHash, ByteSize: int64(len(ad)), CopyPath: "banner.gif", Classification: "confirmed-ad"}}
	if err := validateBlockedArchive(root, block, adsByHash); err != nil {
		t.Fatalf("validateBlockedArchive() rejected an unchanged ad-only archive: %v", err)
	}

	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"01.png", ad}, {"02.png", ad}, {"03.png", []byte("manga page")}})
	if err := validateBlockedArchive(root, block, adsByHash); err == nil {
		t.Fatal("validateBlockedArchive() accepted a changed archive that now has a manga page")
	}
}

func TestValidateCleanupPlanSelectionMatchesCompleteInventory(t *testing.T) {
	root := t.TempDir()
	first := removalEntry{Index: 1, Name: "ad-a.jpg", CRC32: 11, Size: 100, SHA256: "sha-a", CopyPath: "a.jpg"}
	second := removalEntry{Index: 3, Name: "ad-b.jpg", CRC32: 22, Size: 200, SHA256: "sha-b", CopyPath: "b.jpg"}
	inventory := inventoryPlanDocument{
		Version: 1, Root: root, Complete: true, ConfirmedAdCatalogSHA256: "catalog",
		ExactConfirmedMatches: []inventoryMatchDoc{
			{ArchivePath: "Title/Chapter.cbz", ArchiveSize: 1000, ArchiveModTimeNS: 50, EntryIndex: first.Index, EntryName: first.Name, EntryCRC32: first.CRC32, EntrySize: first.Size, SHA256: first.SHA256, ConfirmedAdSHA256: first.SHA256, ConfirmedAdCopy: first.CopyPath},
			{ArchivePath: "Title/Chapter.cbz", ArchiveSize: 1000, ArchiveModTimeNS: 50, EntryIndex: second.Index, EntryName: second.Name, EntryCRC32: second.CRC32, EntrySize: second.Size, SHA256: second.SHA256, ConfirmedAdSHA256: second.SHA256, ConfirmedAdCopy: second.CopyPath},
		},
	}
	plan := cleanupPlan{
		Root:  root,
		Items: []archivePlanItem{{ArchivePath: filepath.Join(root, "Title", "Chapter.cbz"), ArchiveBytes: 1000, ArchiveModTimeNS: 50, Matches: []removalEntry{first, second}}},
	}
	if err := validateCleanupPlanSelection(inventory, plan); err != nil {
		t.Fatalf("complete plan rejected: %v", err)
	}

	plan.Items[0].Matches = plan.Items[0].Matches[:1]
	if err := validateCleanupPlanSelection(inventory, plan); err == nil {
		t.Fatal("plan with one exact inventory match omitted was accepted")
	}

	plan.Items[0].Matches = []removalEntry{first, second}
	plan.Items[0].ArchiveModTimeNS++
	if err := validateCleanupPlanSelection(inventory, plan); err == nil {
		t.Fatal("plan with mismatched inventory archive identity was accepted")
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

func TestRewriteArchiveRestoresSequentialAdRemovalsInOriginalOrder(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	firstAd := []byte("first advertisement")
	secondAd := []byte("second advertisement")
	page := []byte("manga page")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"002.jpg", page}})
	if err := os.MkdirAll(filepath.Join(root, "_ads"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"first.jpg": firstAd, "second.jpg": secondAd} {
		if err := os.WriteFile(filepath.Join(root, "_ads", name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	finalHash := cleanupFileSHA256(t, archivePath)
	records := []model.AdImageRemovedPage{
		{ArchiveAfterSHA256: finalHash, EntryName: "001.jpg", EntryIndex: 0, EntryCRC32: crc32.ChecksumIEEE(firstAd), ImageSHA256: cleanupBytesSHA256(firstAd), CopyPath: "first.jpg"},
		{ArchiveAfterSHA256: finalHash, EntryName: "ad.jpg", EntryIndex: 1, EntryCRC32: crc32.ChecksumIEEE(secondAd), ImageSHA256: cleanupBytesSHA256(secondAd), CopyPath: "second.jpg"},
	}
	result, err := rewriteArchiveWithRestoredAds(root, archivePath, records)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(result.TempPath) })
	archive, err := zip.OpenReader(result.TempPath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	wantNames := []string{"001.jpg", "ad.jpg", "002.jpg"}
	if len(archive.File) != len(wantNames) {
		t.Fatalf("restored entries = %d, want %d", len(archive.File), len(wantNames))
	}
	for index, want := range wantNames {
		if archive.File[index].Name != want {
			t.Fatalf("restored entry %d = %q, want %q", index, archive.File[index].Name, want)
		}
	}
}

func TestValidateExistingUnrestoredRemovalRecordsAllowsChainedCleanup(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "chapter.cbz")
	page := []byte("manga page")
	writeCleanupArchive(t, archivePath, []struct {
		name string
		data []byte
	}{{"0002.jpg", page}})
	if err := os.MkdirAll(filepath.Join(root, "_ads"), 0o700); err != nil {
		t.Fatal(err)
	}
	ad := []byte("previously removed ad")
	if err := os.WriteFile(filepath.Join(root, "_ads", "previous.jpg"), ad, 0o600); err != nil {
		t.Fatal(err)
	}
	archiveHash := cleanupFileSHA256(t, archivePath)
	manifest := restoreManifestDocument{
		FormatVersion: 1,
		RemovedPages: []model.AdImageRemovedPage{{
			ArchivePath: "chapter.cbz", ArchiveSHA256: "before-first-removal", ArchiveAfterSHA256: archiveHash,
			EntryName: "0001.jpg", EntryIndex: 0, ImageSHA256: cleanupBytesSHA256(ad), CopyPath: "previous.jpg",
		}},
	}
	contents, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "_ads", "restore-manifest.json"), contents, 0o600); err != nil {
		t.Fatal(err)
	}
	item := archivePlanItem{ArchivePath: archivePath, ArchiveSHA256: archiveHash}
	if err := validateExistingUnrestoredRemovalRecords(root, []archivePlanItem{item}); err != nil {
		t.Fatalf("valid earlier restore record was rejected: %v", err)
	}
}

func TestOriginalEntryIndexAfterPriorAdRemovals(t *testing.T) {
	tests := []struct {
		name      string
		current   int
		removed   []model.AdImageRemovedPage
		want      int
		wantError bool
	}{
		{name: "no prior removal", current: 3, want: 3},
		{name: "first entry removed", current: 0, removed: []model.AdImageRemovedPage{{EntryIndex: 0}}, want: 1},
		{name: "two earlier positions removed", current: 1, removed: []model.AdImageRemovedPage{{EntryIndex: 2}, {EntryIndex: 0}}, want: 3},
		{name: "duplicate restore position", current: 0, removed: []model.AdImageRemovedPage{{EntryIndex: 0}, {EntryIndex: 0}}, wantError: true},
		{name: "negative current position", current: -1, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := originalEntryIndexAfterPriorAdRemovals(test.current, test.removed)
			if test.wantError {
				if err == nil {
					t.Fatalf("got index %d, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("original index = %d, want %d", got, test.want)
			}
		})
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
