package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestSeedReviewedCleanupPlanPreservesHistoryAndExcludesAmbiguous(t *testing.T) {
	root := t.TempDir()
	sourceRoot := filepath.Join(root, "Manga")
	adsDir := filepath.Join(sourceRoot, "_ads")
	archivePath := filepath.Join(sourceRoot, "Title", "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
		t.Fatal(err)
	}
	confirmed := seedFixturePNGVariant(t, filepath.Join(root, "confirmed.png"), 1)
	ambiguous := seedFixturePNGVariant(t, filepath.Join(root, "ambiguous.png"), 2)
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(archiveFile)
	for _, entry := range []struct {
		name string
		data []byte
	}{{"001.png", confirmed}, {"002.png", ambiguous}} {
		entryWriter, err := writer.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entryWriter.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}
	archiveInfo, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archiveContents, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archiveSum := sha256.Sum256(archiveContents)
	archiveSHA := hex.EncodeToString(archiveSum[:])
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	entry := archive.File[0]
	crc := entry.CRC32
	size := int64(entry.UncompressedSize64)
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	confirmedSHA := imageSHA256(confirmed)
	ambiguousSHA := imageSHA256(ambiguous)

	databasePath := filepath.Join(root, "library.sqlite")
	oldPath := filepath.Join(root, "old.png")
	if err := os.WriteFile(oldPath, seedFixturePNGVariant(t, oldPath, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedImageWithMetadata(context.Background(), databasePath, adsDir, oldPath, "Existing ad", "old archive", "old evidence"); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(adsDir, "restore-manifest.json")
	manifest, err := readRestoreManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest.RemovedPages = append(manifest.RemovedPages, model.AdImageRemovedPage{ArchivePath: "prior/chapter.cbz", ImageSHA256: "prior-image"})
	if err := writeRestoreManifest(manifestPath, manifest); err != nil {
		t.Fatal(err)
	}
	beforeManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}

	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	ads, err := store.ListAdImageSignatures(context.Background(), "confirmed-ad")
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	catalogSHA := confirmedAdCatalogFingerprintForTest(ads)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	planDir := filepath.Join(root, "plan")
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatal(err)
	}
	reviewPath := filepath.Join(planDir, "visual-review-batch-01-20261228.md")
	confirmedLine := fmt.Sprintf("| `%s` | visually confirmed ad |", confirmedSHA)
	ambiguousLine := fmt.Sprintf("| `%s` | uncertain |", ambiguousSHA)
	confirmedCells := strings.Split(confirmedLine, "|")
	ambiguousCells := strings.Split(ambiguousLine, "|")
	confirmedRow := strings.Join(confirmedCells[1:len(confirmedCells)-1], " | ")
	ambiguousRow := strings.Join(ambiguousCells[1:len(ambiguousCells)-1], " | ")
	reviewBytes := []byte(confirmedLine + "\n" + ambiguousLine + "\n")
	if err := os.WriteFile(reviewPath, reviewBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	reviewSum := sha256.Sum256(reviewBytes)
	reviewFileSHA := hex.EncodeToString(reviewSum[:])
	inventoryPath := filepath.Join(planDir, "inventory.json")
	inventoryBytes, err := json.Marshal(map[string]any{"version": 1, "root": sourceRoot, "complete": true, "confirmedAdCatalogSha256": catalogSHA})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inventoryPath, inventoryBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	inventorySum := sha256.Sum256(inventoryBytes)
	plan := map[string]any{
		"version":                  1,
		"planType":                 "visual-review-confirmed-perceptual-ad-removal",
		"root":                     sourceRoot,
		"inventoryPath":            inventoryPath,
		"inventorySha256":          hex.EncodeToString(inventorySum[:]),
		"confirmedAdCatalogSha256": catalogSHA,
		"reviewEvidenceFiles":      []any{map[string]any{"path": reviewPath, "sha256": reviewFileSHA, "candidateRows": 2, "confirmedRows": 1, "ambiguousRows": 1, "nonAdRows": 0}},
		"summary":                  map[string]any{"candidateHashes": 2, "confirmedHashes": 1, "ambiguousExcluded": 1, "nonAdExcluded": 0, "selectedOccurrences": 1, "affectedArchives": 1, "blockedAdOnlyArchives": 0, "unmatchedHashes": 0},
		"selectedSha256":           []string{confirmedSHA},
		"excludedAmbiguousSha256":  []string{ambiguousSHA},
		"excludedNonAdSha256":      []string{},
		"unmatchedSha256":          []string{},
		"candidateReviews": []any{
			map[string]any{"sha256": confirmedSHA, "decision": "confirmed-ad", "evidenceFile": reviewPath, "evidenceLine": 1, "evidenceRow": confirmedRow, "occurrences": 1},
			map[string]any{"sha256": ambiguousSHA, "decision": "ambiguous", "evidenceFile": reviewPath, "evidenceLine": 2, "evidenceRow": ambiguousRow, "occurrences": 0},
		},
		"items": []any{map[string]any{
			"archivePath": archivePath, "archiveSha256": archiveSHA, "archiveBytes": archiveInfo.Size(), "archiveModTimeNs": archiveInfo.ModTime().UnixNano(), "beforePageCount": 2, "afterPageCount": 1, "state": "pending",
			"matches": []any{map[string]any{"index": 0, "name": "001.png", "crc32": crc, "size": size, "sha256": confirmedSHA, "copyPath": "sha256-" + confirmedSHA + ".png"}},
		}},
		"blockedItems": []any{},
	}
	planBytes, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(planDir, "reviewed-cleanup-plan.json")
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	badPlan := plan
	badItems := badPlan["items"].([]any)
	badArchive := badItems[0].(map[string]any)
	badMatches := badArchive["matches"].([]any)
	badMatch := badMatches[0].(map[string]any)
	badMatch["copyPath"] = "sha256-" + ambiguousSHA + ".png"
	badPlanBytes, err := json.Marshal(badPlan)
	if err != nil {
		t.Fatal(err)
	}
	badPlanPath := filepath.Join(planDir, "reviewed-cleanup-plan-bad-copy-path.json")
	if err := os.WriteFile(badPlanPath, badPlanBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := seedReviewedCleanupPlan(context.Background(), databasePath, adsDir, sourceRoot, badPlanPath, false, 1, 1); err == nil {
		t.Fatal("dry run accepted a copy path bound to a different image hash")
	}

	validated, err := seedReviewedCleanupPlan(context.Background(), databasePath, adsDir, sourceRoot, planPath, false, 1, 1)
	if err != nil || validated.ConfirmedHashes != 1 || validated.AmbiguousExcluded != 1 {
		t.Fatalf("dry-run result = %+v, err=%v", validated, err)
	}
	afterManifest, err := os.ReadFile(manifestPath)
	if err != nil || string(afterManifest) != string(beforeManifest) {
		t.Fatalf("dry run changed existing restore manifest: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(adsDir, "sha256-"+confirmedSHA+".png")); !os.IsNotExist(err) {
		t.Fatalf("dry run created the new preserved copy: %v", err)
	}

	seeded, err := seedReviewedCleanupPlan(context.Background(), databasePath, adsDir, sourceRoot, planPath, true, 1, 1)
	if err != nil || seeded.ConfirmedHashes != 1 || seeded.CopiesCreated != 1 {
		t.Fatalf("apply result = %+v, err=%v", seeded, err)
	}
	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	registered, err := store.ListAdImageSignatures(context.Background(), "confirmed-ad")
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if len(registered) != 2 {
		_ = store.Close()
		t.Fatalf("registered confirmed signatures = %d; want prior plus selected", len(registered))
	}
	for _, signature := range registered {
		if signature.SHA256 == ambiguousSHA {
			_ = store.Close()
			t.Fatal("ambiguous hash was registered")
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	manifest, err = readRestoreManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.KnownAds) != 2 || len(manifest.RemovedPages) != 1 || manifest.RemovedPages[0].ImageSHA256 != "prior-image" {
		t.Fatalf("manifest did not preserve prior records: known=%d removed=%+v", len(manifest.KnownAds), manifest.RemovedPages)
	}
	copyBytes, err := os.ReadFile(filepath.Join(adsDir, "sha256-"+confirmedSHA+".png"))
	if err != nil || imageSHA256(copyBytes) != confirmedSHA {
		t.Fatalf("confirmed ad copy hash = %s, err=%v", imageSHA256(copyBytes), err)
	}
	if _, err := os.Stat(filepath.Join(adsDir, "sha256-"+ambiguousSHA+".png")); !os.IsNotExist(err) {
		t.Fatalf("ambiguous hash copy exists: %v", err)
	}

	if _, err := seedReviewedCleanupPlan(context.Background(), databasePath, adsDir, sourceRoot, planPath, true, 1, 1); err != nil {
		t.Fatalf("idempotent seed error = %v", err)
	}
	manifest, err = readRestoreManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.KnownAds) != 2 || len(manifest.RemovedPages) != 1 {
		t.Fatalf("idempotent seed duplicated restore metadata: known=%d removed=%d", len(manifest.KnownAds), len(manifest.RemovedPages))
	}
}

func confirmedAdCatalogFingerprintForTest(ads []model.AdImageSignature) string {
	type row struct {
		SHA256         string `json:"sha256"`
		ByteSize       int64  `json:"byteSize"`
		PerceptualAlgo string `json:"perceptualAlgorithm"`
		PerceptualHash string `json:"perceptualHash"`
		CopyPath       string `json:"copyPath"`
	}
	rows := make([]row, 0, len(ads))
	for _, ad := range ads {
		rows = append(rows, row{ad.SHA256, ad.ByteSize, ad.PerceptualAlgo, ad.PerceptualHash, ad.CopyPath})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].SHA256 < rows[j].SHA256 })
	data, _ := json.Marshal(rows)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
