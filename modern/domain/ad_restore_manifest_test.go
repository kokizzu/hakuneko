package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestAppendAdImageRestoreRecordsRebasesEarlierPendingRemoval(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adsDir := filepath.Join(root, "_ads")
	if err := os.MkdirAll(adsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SaveAdImageSignature(ctx, model.AdImageSignature{
		SHA256: stringsOf('a', 64), PerceptualHash: stringsOf('b', 16), Width: 1, Height: 1,
		Classification: "confirmed-ad", CopyPath: "old-ad.jpg",
	}); err != nil {
		t.Fatal(err)
	}

	oldImage := []byte("first confirmed advertisement")
	newImage := []byte("second confirmed advertisement")
	if err := os.WriteFile(filepath.Join(adsDir, "old-ad.jpg"), oldImage, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adsDir, "new-ad.jpg"), newImage, 0o600); err != nil {
		t.Fatal(err)
	}
	oldHash := testSHA256(oldImage)
	newHash := testSHA256(newImage)
	manifest := model.AdImageRestoreManifest{
		FormatVersion: 1,
		KnownAds:      []model.AdImageRestoreKnown{},
		RemovedPages: []model.AdImageRemovedPage{{
			ArchivePath: "chapter.cbz", ArchiveSHA256: "original-hash", ArchiveAfterSHA256: "current-hash",
			EntryName: "old-ad.jpg", EntryIndex: 0, ImageSHA256: oldHash, CopyPath: "old-ad.jpg",
		}},
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(adsDir, "restore-manifest.json")
	if err := os.WriteFile(manifestPath, manifestBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	archivePath := filepath.Join(root, "chapter.cbz")
	newRecord := model.AdImageRemovedPage{
		ArchiveSHA256: "current-hash", EntryName: "new-ad.jpg", EntryIndex: 1,
		EntryCRC32: 1, ImageSHA256: newHash, CopyPath: "new-ad.jpg",
	}
	if err := AppendAdImageRestoreRecords(ctx, store, root, archivePath, "final-hash", []model.AdImageRemovedPage{newRecord}); err != nil {
		t.Fatal(err)
	}

	manifestBytes, err = os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.RemovedPages) != 2 {
		t.Fatalf("restore record count = %d, want 2", len(manifest.RemovedPages))
	}
	for _, record := range manifest.RemovedPages {
		if record.ArchiveAfterSHA256 != "final-hash" {
			t.Fatalf("record for %s points to post-cleanup hash %q, want final-hash", record.EntryName, record.ArchiveAfterSHA256)
		}
	}
}

func stringsOf(character rune, count int) string {
	result := make([]rune, count)
	for index := range result {
		result[index] = character
	}
	return string(result)
}

func testSHA256(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
