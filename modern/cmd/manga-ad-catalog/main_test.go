package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestSeedImageStoresConfirmedSignatureCopyAndRestoreManifest(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	adsDir := filepath.Join(root, "Manga", "_ads")
	samplePath := filepath.Join(root, "sample.png")
	contents := seedFixturePNG(t, samplePath)

	if err := seedImage(context.Background(), databasePath, adsDir, samplePath); err != nil {
		t.Fatalf("seedImage() error = %v", err)
	}
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	ads, err := store.ListAdImageSignatures(context.Background(), "confirmed-ad")
	if err != nil {
		t.Fatal(err)
	}
	if len(ads) != 1 || ads[0].Width != 320 || ads[0].Height != 180 || ads[0].Format != "png" {
		t.Fatalf("database ad signatures = %+v; want one confirmed 320x180 PNG", ads)
	}
	copyPath := filepath.Join(adsDir, ads[0].CopyPath)
	copyContents, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatalf("read preserved image copy: %v", err)
	}
	if !bytes.Equal(copyContents, contents) {
		t.Fatal("preserved image copy does not match the sample bytes")
	}
	manifestBytes, err := os.ReadFile(filepath.Join(adsDir, "restore-manifest.json"))
	if err != nil {
		t.Fatalf("read restore manifest: %v", err)
	}
	var manifest restoreManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatalf("decode restore manifest: %v", err)
	}
	if manifest.FormatVersion != restoreManifestVersion || len(manifest.KnownAds) != 1 || manifest.KnownAds[0].SHA256 != ads[0].SHA256 || manifest.KnownAds[0].CopyPath != ads[0].CopyPath {
		t.Fatalf("restore manifest = %+v; want one hash-bound image copy", manifest)
	}
	if len(manifest.RemovedPages) != 0 {
		t.Fatalf("seed manifest has %d removed archive entries; want none", len(manifest.RemovedPages))
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	if err := seedImage(context.Background(), databasePath, adsDir, samplePath); err != nil {
		t.Fatalf("repeat seedImage() error = %v", err)
	}
	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ads, err = store.ListAdImageSignatures(context.Background(), "confirmed-ad")
	if err != nil || len(ads) != 1 {
		t.Fatalf("repeat seed created duplicate rows: ads=%+v err=%v", ads, err)
	}
}

func TestSeedImageRefusesToOverwriteHashBoundCopy(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	adsDir := filepath.Join(root, "Manga", "_ads")
	samplePath := filepath.Join(root, "sample.png")
	seedFixturePNG(t, samplePath)
	if err := seedImage(context.Background(), databasePath, adsDir, samplePath); err != nil {
		t.Fatal(err)
	}
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	ads, err := store.ListAdImageSignatures(context.Background(), "confirmed-ad")
	if err != nil || len(ads) != 1 {
		t.Fatalf("read seeded signature = %+v, err=%v", ads, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adsDir, ads[0].CopyPath), []byte("wrong copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := seedImage(context.Background(), databasePath, adsDir, samplePath); err == nil {
		t.Fatal("seedImage() overwrote a mismatching hash-bound copy")
	}
}

func TestSeedImagePersistsSpecificAdvertisementEvidence(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	adsDir := filepath.Join(root, "Manga", "_ads")
	samplePath := filepath.Join(root, "sample.png")
	seedFixturePNG(t, samplePath)

	if err := seedImageWithMetadata(context.Background(), databasePath, adsDir, samplePath, "Casino banner ad", "KomikIndoID Chapter 4", "Visually verified as a gambling banner in repeated first pages"); err != nil {
		t.Fatalf("seedImageWithMetadata() error = %v", err)
	}
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ads, err := store.ListAdImageSignatures(context.Background(), "confirmed-ad")
	if err != nil || len(ads) != 1 {
		t.Fatalf("read confirmed signature = %+v, err=%v", ads, err)
	}
	if ads[0].Description != "Casino banner ad" || ads[0].Source != "KomikIndoID Chapter 4" {
		t.Fatalf("signature metadata = %+v", ads[0])
	}
	manifestBytes, err := os.ReadFile(filepath.Join(adsDir, "restore-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest restoreManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.KnownAds) != 1 || manifest.KnownAds[0].Source != "KomikIndoID Chapter 4" || manifest.KnownAds[0].Evidence != "Visually verified as a gambling banner in repeated first pages" {
		t.Fatalf("restore manifest evidence = %+v", manifest.KnownAds)
	}
}

func TestSeedReviewedVariantsVerifiesAndRegistersHashBoundArchiveEntries(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	adsDir := filepath.Join(root, "Manga", "_ads")
	sourceRoot := filepath.Join(root, "Manga")
	archiveRelative := "MangaBuddy/Title/Chapter 1.cbz"
	archivePath := filepath.Join(sourceRoot, archiveRelative)
	contents := seedFixturePNG(t, filepath.Join(root, "ad.png"))
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(archiveFile)
	entryWriter, err := writer.Create("001.png")
	if err != nil {
		_ = archiveFile.Close()
		t.Fatal(err)
	}
	if _, err := entryWriter.Write(contents); err != nil {
		_ = archiveFile.Close()
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		_ = archiveFile.Close()
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}
	archiveInfo, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archiveEntry := archive.File[0]
	candidate := reviewedAdVariantCandidate{
		Family: "MangaBuddy", Classification: "confirmed-ad", SHA256: imageSHA256(contents),
		ArchivePath: archiveRelative, ArchiveSize: archiveInfo.Size(), ArchiveModTimeNS: archiveInfo.ModTime().UnixNano(),
		EntryIndex: 0, EntryName: archiveEntry.Name, EntryCRC32: archiveEntry.CRC32, EntrySize: int64(archiveEntry.UncompressedSize64),
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	plan := reviewedAdVariantsPlan{
		Version: 1, ReviewedAt: "2026-12-24T15:00:00+08:00", SourceRoot: sourceRoot,
		Review: reviewedAdVariantsReview{
			MangaBuddy: reviewedAdFamilySummary{UniqueHashes: 1, Confirmed: 1},
		},
		Candidates: []reviewedAdVariantCandidate{candidate},
	}
	planPath := filepath.Join(root, "reviewed-plan.json")
	planBytes, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	validated, err := seedReviewedVariants(context.Background(), databasePath, adsDir, sourceRoot, planPath, false)
	if err != nil {
		t.Fatalf("seedReviewedVariants() dry run error = %v", err)
	}
	if validated != 1 {
		t.Fatalf("validated candidates = %d; want 1", validated)
	}
	if _, err := os.Stat(adsDir); !os.IsNotExist(err) {
		t.Fatalf("dry run changed the ad catalog directory: %v", err)
	}
	seeded, err := seedReviewedVariants(context.Background(), databasePath, adsDir, sourceRoot, planPath, true)
	if err != nil {
		t.Fatalf("seedReviewedVariants() error = %v", err)
	}
	if seeded != 1 {
		t.Fatalf("seeded candidates = %d; want 1", seeded)
	}
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	ads, err := store.ListAdImageSignatures(context.Background(), "confirmed-ad")
	if err != nil || len(ads) != 1 || ads[0].SHA256 != candidate.SHA256 {
		_ = store.Close()
		t.Fatalf("confirmed ad signatures = %+v, err=%v; want the verified archive image", ads, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	copyBytes, err := os.ReadFile(filepath.Join(adsDir, ads[0].CopyPath))
	if err != nil || !bytes.Equal(copyBytes, contents) {
		t.Fatalf("preserved image copy matches archive entry = %t, err=%v", bytes.Equal(copyBytes, contents), err)
	}
}

func TestSeedReviewedVariantsValidatesEveryCandidateBeforeCatalogWrites(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	adsDir := filepath.Join(root, "Manga", "_ads")
	sourceRoot := filepath.Join(root, "Manga")
	archiveRelative := "MangaBuddy/Title/Chapter 1.cbz"
	archivePath := filepath.Join(sourceRoot, archiveRelative)
	contents := seedFixturePNG(t, filepath.Join(root, "ad.png"))
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
		t.Fatal(err)
	}
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(archiveFile)
	entryWriter, err := writer.Create("001.png")
	if err != nil {
		_ = archiveFile.Close()
		t.Fatal(err)
	}
	if _, err := entryWriter.Write(contents); err != nil {
		_ = archiveFile.Close()
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		_ = archiveFile.Close()
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}
	archiveInfo, err := os.Stat(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archiveEntry := archive.File[0]
	candidate := reviewedAdVariantCandidate{
		Family: "MangaBuddy", Classification: "confirmed-ad", SHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		ArchivePath: archiveRelative, ArchiveSize: archiveInfo.Size(), ArchiveModTimeNS: archiveInfo.ModTime().UnixNano(),
		EntryIndex: 0, EntryName: archiveEntry.Name, EntryCRC32: archiveEntry.CRC32, EntrySize: int64(archiveEntry.UncompressedSize64),
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	plan := reviewedAdVariantsPlan{
		Version: 1, ReviewedAt: "2026-12-24T15:00:00+08:00", SourceRoot: sourceRoot,
		Review:     reviewedAdVariantsReview{MangaBuddy: reviewedAdFamilySummary{UniqueHashes: 1, Confirmed: 1}},
		Candidates: []reviewedAdVariantCandidate{candidate},
	}
	planPath := filepath.Join(root, "reviewed-plan.json")
	planBytes, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := seedReviewedVariants(context.Background(), databasePath, adsDir, sourceRoot, planPath, true); err == nil {
		t.Fatal("seedReviewedVariants() accepted a candidate whose exact bytes do not match its reviewed hash")
	}
	if _, err := os.Stat(adsDir); !os.IsNotExist(err) {
		t.Fatalf("ad catalog directory exists after failed prevalidation: %v", err)
	}
}

func TestSyncConfirmedAdsCopiesSignaturesAndPreservesTargetRestoreHistory(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "source", "_ads")
	targetDir := filepath.Join(root, "target", "_ads")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sourceImage := seedFixturePNG(t, filepath.Join(root, "source-image.png"))
	sourceSignature := fixtureKnownAd(sourceImage, "source.png")
	if err := os.WriteFile(filepath.Join(sourceDir, sourceSignature.CopyPath), sourceImage, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFixtureManifest(t, sourceDir, restoreManifest{FormatVersion: restoreManifestVersion, KnownAds: []knownAdImage{sourceSignature}, RemovedPages: []model.AdImageRemovedPage{}})

	targetImage := seedFixturePNGVariant(t, filepath.Join(root, "target-image.png"), 71)
	targetSignature := fixtureKnownAd(targetImage, "target.png")
	if err := os.WriteFile(filepath.Join(targetDir, targetSignature.CopyPath), targetImage, 0o644); err != nil {
		t.Fatal(err)
	}
	removed := model.AdImageRemovedPage{ArchivePath: "Old Title/Chapter 1.cbz", ImageSHA256: targetSignature.SHA256, CopyPath: targetSignature.CopyPath}
	writeFixtureManifest(t, targetDir, restoreManifest{FormatVersion: restoreManifestVersion, KnownAds: []knownAdImage{targetSignature}, RemovedPages: []model.AdImageRemovedPage{removed}})

	copied, err := syncConfirmedAds(sourceDir, targetDir)
	if err != nil {
		t.Fatalf("syncConfirmedAds() error = %v", err)
	}
	if copied != 1 {
		t.Fatalf("syncConfirmedAds() copied %d entries; want 1 new confirmed signature", copied)
	}
	copyContents, err := os.ReadFile(filepath.Join(targetDir, sourceSignature.CopyPath))
	if err != nil || !bytes.Equal(copyContents, sourceImage) {
		t.Fatalf("synced ad copy = %d bytes, err=%v; want exact source image", len(copyContents), err)
	}
	manifest, err := readRestoreManifest(filepath.Join(targetDir, "restore-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.KnownAds) != 2 || len(manifest.RemovedPages) != 1 || manifest.RemovedPages[0].ArchivePath != removed.ArchivePath {
		t.Fatalf("target manifest after sync = %+v; want merged ad catalog with original restore history", manifest)
	}
	if manifest.KnownAds[0].SHA256 != targetSignature.SHA256 || manifest.KnownAds[1].SHA256 != sourceSignature.SHA256 {
		t.Fatalf("target known ads after sync = %+v; want target entry retained and source entry appended", manifest.KnownAds)
	}
	copied, err = syncConfirmedAds(sourceDir, targetDir)
	if err != nil || copied != 0 {
		t.Fatalf("repeat sync copied %d entries, err=%v; want idempotent no-op", copied, err)
	}
}

func TestSyncConfirmedAdsRejectsBadSourceHashBeforeChangingTargetManifest(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "source", "_ads")
	targetDir := filepath.Join(root, "target", "_ads")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := seedFixturePNG(t, filepath.Join(root, "source-image.png"))
	known := fixtureKnownAd(contents, "source.png")
	if err := os.WriteFile(filepath.Join(sourceDir, known.CopyPath), []byte("not the source image"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFixtureManifest(t, sourceDir, restoreManifest{FormatVersion: restoreManifestVersion, KnownAds: []knownAdImage{known}, RemovedPages: []model.AdImageRemovedPage{}})
	targetBefore := restoreManifest{FormatVersion: restoreManifestVersion, KnownAds: []knownAdImage{}, RemovedPages: []model.AdImageRemovedPage{}}
	writeFixtureManifest(t, targetDir, targetBefore)

	if _, err := syncConfirmedAds(sourceDir, targetDir); err == nil {
		t.Fatal("syncConfirmedAds() accepted a source image whose bytes do not match its manifest hash")
	}
	manifest, err := readRestoreManifest(filepath.Join(targetDir, "restore-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.KnownAds) != 0 || len(manifest.RemovedPages) != 0 {
		t.Fatalf("target manifest changed after failed sync: %+v", manifest)
	}
}

func TestVerifyAdCopiesChecksKnownAdsAndDeduplicatesRemovalRecords(t *testing.T) {
	root := t.TempDir()
	adsDir := filepath.Join(root, "Manga", "_ads")
	if err := os.MkdirAll(adsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := seedFixturePNG(t, filepath.Join(root, "ad.png"))
	known := fixtureKnownAd(contents, "sha256-"+imageSHA256(contents)+".png")
	if err := os.WriteFile(filepath.Join(adsDir, known.CopyPath), contents, 0o600); err != nil {
		t.Fatal(err)
	}
	removed := model.AdImageRemovedPage{
		ArchivePath: "Title/chapter.cbz",
		ImageSHA256: known.SHA256,
		CopyPath:    known.CopyPath,
	}
	writeFixtureManifest(t, adsDir, restoreManifest{
		FormatVersion: restoreManifestVersion,
		KnownAds:      []knownAdImage{known},
		RemovedPages:  []model.AdImageRemovedPage{removed, removed},
	})

	summary, err := verifyAdCopies(adsDir)
	if err != nil {
		t.Fatalf("verifyAdCopies() error = %v", err)
	}
	if summary.KnownAds != 1 || summary.RemovedPages != 2 || summary.UniqueCopies != 1 {
		t.Fatalf("verification summary = %+v; want 1 known ad, 2 restore records, and 1 verified copy", summary)
	}
}

func TestVerifyAdCopiesRejectsMissingOrChangedCopies(t *testing.T) {
	for _, test := range []struct {
		name      string
		writeCopy bool
		contents  []byte
	}{
		{name: "missing", writeCopy: false},
		{name: "changed", writeCopy: true, contents: []byte("wrong ad bytes")},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			adsDir := filepath.Join(root, "Manga", "_ads")
			if err := os.MkdirAll(adsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			original := seedFixturePNG(t, filepath.Join(root, "ad.png"))
			copyPath := "sha256-" + imageSHA256(original) + ".png"
			if test.writeCopy {
				if err := os.WriteFile(filepath.Join(adsDir, copyPath), test.contents, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			writeFixtureManifest(t, adsDir, restoreManifest{
				FormatVersion: restoreManifestVersion,
				RemovedPages: []model.AdImageRemovedPage{{
					ArchivePath: "Title/chapter.cbz",
					ImageSHA256: imageSHA256(original),
					CopyPath:    copyPath,
				}},
			})

			if _, err := verifyAdCopies(adsDir); err == nil {
				t.Fatal("verifyAdCopies() accepted a missing or changed image copy")
			}
		})
	}
}

func TestVerifyAdCopiesRejectsNonCanonicalPathEvenWhenDeduplicated(t *testing.T) {
	root := t.TempDir()
	adsDir := filepath.Join(root, "Manga", "_ads")
	if err := os.MkdirAll(adsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := seedFixturePNG(t, filepath.Join(root, "ad.png"))
	copyPath := "sha256-" + imageSHA256(contents) + ".png"
	if err := os.WriteFile(filepath.Join(adsDir, copyPath), contents, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFixtureManifest(t, adsDir, restoreManifest{
		FormatVersion: restoreManifestVersion,
		RemovedPages: []model.AdImageRemovedPage{
			{ArchivePath: "Title/chapter.cbz", ImageSHA256: imageSHA256(contents), CopyPath: copyPath},
			{ArchivePath: "Title/another-chapter.cbz", ImageSHA256: imageSHA256(contents), CopyPath: "nested/../" + copyPath},
		},
	})

	if _, err := verifyAdCopies(adsDir); err == nil {
		t.Fatal("verifyAdCopies() accepted a non-canonical path after the same copy was already verified")
	}
}

func fixtureKnownAd(contents []byte, copyPath string) knownAdImage {
	hash := imageSHA256(contents)
	return knownAdImage{
		SHA256: hash, ByteSize: int64(len(contents)), Classification: "confirmed-ad",
		Description: "fixture ad", Evidence: "fixture evidence", CopyPath: copyPath,
	}
}

func writeFixtureManifest(t *testing.T, adsDir string, manifest restoreManifest) {
	t.Helper()
	contents, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adsDir, "restore-manifest.json"), contents, 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedFixturePNG(t *testing.T, path string) []byte {
	return seedFixturePNGVariant(t, path, 0)
}

func seedFixturePNGVariant(t *testing.T, path string, offset int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			shade := uint8((x + y + offset) % 255)
			img.SetRGBA(x, y, color.RGBA{R: shade, G: 255 - shade, B: 40, A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return contents
}
