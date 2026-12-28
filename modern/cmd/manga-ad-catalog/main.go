package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

const restoreManifestVersion = 1
const defaultAdDescription = "Translator or fansubber promotional image confirmed from the user-provided example"
const defaultAdEvidence = "provided example image inspected by the user and assistant"

type restoreManifest = model.AdImageRestoreManifest
type knownAdImage = model.AdImageRestoreKnown

type reviewedAdFamilySummary struct {
	UniqueHashes   int    `json:"uniqueHashes"`
	Confirmed      int    `json:"confirmed"`
	Uncertain      int    `json:"uncertain"`
	FalsePositives int    `json:"falsePositives"`
	Method         string `json:"method,omitempty"`
}

type reviewedAdVariantsReview struct {
	MangaBuddy reviewedAdFamilySummary `json:"MangaBuddy"`
	KSGroup    reviewedAdFamilySummary `json:"KSGroup"`
}

type reviewedAdVariantCandidate struct {
	Family            string `json:"family"`
	Classification    string `json:"classification"`
	SHA256            string `json:"sha256"`
	ArchivePath       string `json:"archivePath"`
	ArchiveSize       int64  `json:"archiveSize"`
	ArchiveModTimeNS  int64  `json:"archiveModTimeNs"`
	EntryIndex        int    `json:"entryIndex"`
	EntryName         string `json:"entryName"`
	EntryCRC32        uint32 `json:"entryCrc32"`
	EntrySize         int64  `json:"entrySize"`
	Width             int    `json:"width"`
	Height            int    `json:"height"`
	Format            string `json:"format"`
	PerceptualHash    string `json:"perceptualHash"`
	PreservedCopyPath string `json:"preservedCopyPath,omitempty"`
}

type reviewedAdVariantsPlan struct {
	Version               int                          `json:"version"`
	ReviewedAt            string                       `json:"reviewedAt"`
	SourceRoot            string                       `json:"sourceRoot"`
	Review                reviewedAdVariantsReview     `json:"review"`
	Candidates            []reviewedAdVariantCandidate `json:"candidates"`
	RevalidatedAt         string                       `json:"revalidatedAt,omitempty"`
	RevalidatedFromSHA256 string                       `json:"revalidatedFromSha256,omitempty"`
}

type reviewedAdVariantRevalidationResult struct {
	Family              string `json:"family"`
	SHA256              string `json:"sha256"`
	PreviousArchive     string `json:"previousArchive"`
	Status              string `json:"status"`
	CurrentArchive      string `json:"currentArchive,omitempty"`
	EntryIndex          int    `json:"entryIndex,omitempty"`
	EntryName           string `json:"entryName,omitempty"`
	PreservedCopyPath   string `json:"preservedCopyPath,omitempty"`
	PreservedReferences int    `json:"preservedReferences,omitempty"`
	Detail              string `json:"detail,omitempty"`
}

type reviewedAdVariantsRevalidationReport struct {
	Version         int                                   `json:"version"`
	CheckedAt       string                                `json:"checkedAt"`
	SourceRoot      string                                `json:"sourceRoot"`
	InputPlan       string                                `json:"inputPlan"`
	InputPlanSHA256 string                                `json:"inputPlanSha256"`
	OutputPlan      string                                `json:"outputPlan"`
	InputCandidates int                                   `json:"inputCandidates"`
	Revalidated     int                                   `json:"revalidated"`
	Preserved       int                                   `json:"preserved"`
	Missing         int                                   `json:"missing"`
	Blocked         int                                   `json:"blocked"`
	Results         []reviewedAdVariantRevalidationResult `json:"results"`
}

type verifiedReviewedAdVariant struct {
	candidate reviewedAdVariantCandidate
	contents  []byte
}

func main() {
	database := flag.String("database", "", "HakuNeko SQLite database")
	adsDir := flag.String("ads-dir", "", "directory for ad image copies and restore-manifest.json")
	sample := flag.String("sample", "", "user-provided ad image to register as confirmed")
	reviewedPlan := flag.String("reviewed-variants-plan", "", "hash-bound, visually reviewed ad variant plan to seed")
	reviewedCleanupPlan := flag.String("reviewed-cleanup-plan", "", "hash-bound 252-confirmed/3-ambiguous visual-review cleanup plan to seed")
	seedReviewedCleanup := flag.Bool("seed-reviewed-cleanup-plan", false, "preserve and register confirmed hashes from --reviewed-cleanup-plan")
	reviewOnly := flag.Bool("review-only", false, "validate a reviewed ad variant plan without changing the catalog")
	sourceRoot := flag.String("source-root", "", "Manga root containing archive entries referenced by the reviewed plan")
	rebuildReviewedPlan := flag.String("rebuild-reviewed-variants-plan", "", "previous reviewed variants plan to revalidate against current archives")
	rebuiltPlanOutput := flag.String("rebuilt-variants-plan-output", "", "new review-only plan output path")
	revalidationReport := flag.String("revalidation-report", "", "candidate-level revalidation evidence report output path")
	syncFrom := flag.String("sync-from", "", "copy the hash-verified confirmed-ad catalog from another _ads directory")
	verifyCopies := flag.Bool("verify-copies", false, "read-only verify every image copy referenced by this _ads manifest")
	description := flag.String("description", defaultAdDescription, "why the image is classified as an advertisement")
	source := flag.String("source", "", "where the sample image was found (defaults to the sample filename)")
	evidence := flag.String("evidence", defaultAdEvidence, "review evidence supporting the classification")
	flag.Parse()
	if strings.TrimSpace(*reviewedCleanupPlan) != "" {
		if strings.TrimSpace(*reviewedPlan) != "" || *reviewOnly == *seedReviewedCleanup {
			fmt.Fprintln(os.Stderr, "--reviewed-cleanup-plan requires exactly one of --review-only or --seed-reviewed-cleanup-plan and cannot be combined with --reviewed-variants-plan")
			os.Exit(2)
		}
		result, err := seedReviewedCleanupPlan(context.Background(), *database, *adsDir, *sourceRoot, *reviewedCleanupPlan, *seedReviewedCleanup, 252, 3)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if *seedReviewedCleanup {
			fmt.Printf("Seeded %d visually confirmed ad hashes, excluded %d ambiguous hashes, verified %d occurrences, created %d preserved copies in %s; existing restore history was retained\n", result.ConfirmedHashes, result.AmbiguousExcluded, result.Occurrences, result.CopiesCreated, *adsDir)
		} else {
			fmt.Printf("Validated %d visually confirmed ad hashes, excluded %d ambiguous hashes, verified %d occurrences; no catalog or copies changed\n", result.ConfirmedHashes, result.AmbiguousExcluded, result.Occurrences)
		}
		return
	}
	if *seedReviewedCleanup {
		fmt.Fprintln(os.Stderr, "--seed-reviewed-cleanup-plan requires --reviewed-cleanup-plan")
		os.Exit(2)
	}
	if strings.TrimSpace(*rebuildReviewedPlan) != "" {
		report, err := rebuildReviewedVariantsPlan(*sourceRoot, *adsDir, *rebuildReviewedPlan, *rebuiltPlanOutput, *revalidationReport, time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("Revalidated %d/%d reviewed ad variants (%d from preserved copies); %d missing and %d blocked. New review-only plan: %s; evidence: %s\n", report.Revalidated, report.InputCandidates, report.Preserved, report.Missing, report.Blocked, report.OutputPlan, *revalidationReport)
		return
	}
	if strings.TrimSpace(*reviewedPlan) != "" {
		count, err := seedReviewedVariants(context.Background(), *database, *adsDir, *sourceRoot, *reviewedPlan, !*reviewOnly)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if *reviewOnly {
			fmt.Printf("Validated %d reviewed exact ad variants from %s; no catalog changed\n", count, *reviewedPlan)
		} else {
			fmt.Printf("Registered %d reviewed exact ad variants from %s into %s\n", count, *reviewedPlan, *adsDir)
		}
		return
	}
	if *verifyCopies {
		summary, err := verifyAdCopies(*adsDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("verified %d unique preserved image copies for %d confirmed ads and %d removal records in %s\n", summary.UniqueCopies, summary.KnownAds, summary.RemovedPages, *adsDir)
		return
	}
	if strings.TrimSpace(*syncFrom) != "" {
		copied, err := syncConfirmedAds(*syncFrom, *adsDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("Synchronized %d confirmed ad signatures into %s; existing removal history was preserved\n", copied, *adsDir)
		return
	}
	if err := seedImageWithMetadata(context.Background(), *database, *adsDir, *sample, *description, *source, *evidence); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type adCopyVerificationSummary struct {
	KnownAds     int
	RemovedPages int
	UniqueCopies int
}

func verifyAdCopies(adsDir string) (adCopyVerificationSummary, error) {
	var summary adCopyVerificationSummary
	if strings.TrimSpace(adsDir) == "" {
		return summary, errors.New("ad image directory is required")
	}
	manifestPath := filepath.Join(adsDir, "restore-manifest.json")
	info, err := os.Lstat(manifestPath)
	if err != nil {
		return summary, fmt.Errorf("inspect ad restore manifest: %w", err)
	}
	if !info.Mode().IsRegular() {
		return summary, errors.New("ad restore manifest is not a regular file")
	}
	manifest, err := readRestoreManifest(manifestPath)
	if err != nil {
		return summary, fmt.Errorf("read ad restore manifest: %w", err)
	}
	verified := make(map[string]string, len(manifest.KnownAds))
	for _, known := range manifest.KnownAds {
		if known.Classification != "confirmed-ad" {
			continue
		}
		key, err := preservedAdCopyName(known.CopyPath)
		if err != nil {
			return summary, fmt.Errorf("verify confirmed ad %s: %w", known.SHA256, err)
		}
		if previousHash, exists := verified[key]; exists {
			if !strings.EqualFold(previousHash, known.SHA256) {
				return summary, fmt.Errorf("manifest copy path %q is assigned conflicting image hashes", known.CopyPath)
			}
			summary.KnownAds++
			continue
		}
		if err := validateKnownAdCopy(adsDir, known); err != nil {
			return summary, fmt.Errorf("verify confirmed ad %s: %w", known.SHA256, err)
		}
		verified[key] = known.SHA256
		summary.KnownAds++
	}
	for _, record := range manifest.RemovedPages {
		key, err := preservedAdCopyName(record.CopyPath)
		if err != nil {
			return summary, fmt.Errorf("verify removed image %s: %w", record.ImageSHA256, err)
		}
		if previousHash, exists := verified[key]; exists {
			if !strings.EqualFold(previousHash, record.ImageSHA256) {
				return summary, fmt.Errorf("manifest copy path %q is assigned conflicting image hashes", record.CopyPath)
			}
		} else {
			if err := validateRemovedAdCopy(adsDir, record); err != nil {
				return summary, fmt.Errorf("verify removed image %s: %w", record.ImageSHA256, err)
			}
			verified[key] = record.ImageSHA256
		}
		summary.RemovedPages++
	}
	summary.UniqueCopies = len(verified)
	return summary, nil
}

func validateRemovedAdCopy(adsDir string, record model.AdImageRemovedPage) error {
	copyName, err := preservedAdCopyName(record.CopyPath)
	if err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Join(adsDir, copyName))
	if err != nil {
		return fmt.Errorf("inspect preserved copy: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("preserved image copy is not a regular file")
	}
	return validateKnownAdCopy(adsDir, knownAdImage{SHA256: record.ImageSHA256, ByteSize: info.Size(), CopyPath: copyName})
}

func preservedAdCopyName(copyPath string) (string, error) {
	if strings.TrimSpace(copyPath) == "" {
		return "", errors.New("preserved image path is empty")
	}
	copyName := filepath.Clean(filepath.FromSlash(copyPath))
	if filepath.IsAbs(copyName) || filepath.Base(copyName) != copyName || copyName == "." || strings.Contains(copyPath, "\\") || filepath.ToSlash(copyName) != copyPath {
		return "", errors.New("preserved image path must be a plain filename inside _ads")
	}
	return copyName, nil
}

func syncConfirmedAds(sourceAdsDir, targetAdsDir string) (int, error) {
	if strings.TrimSpace(sourceAdsDir) == "" || strings.TrimSpace(targetAdsDir) == "" {
		return 0, errors.New("source and destination ad directories are required")
	}
	sourceManifest, err := readRestoreManifest(filepath.Join(sourceAdsDir, "restore-manifest.json"))
	if err != nil {
		return 0, fmt.Errorf("read source ad catalog: %w", err)
	}
	if len(sourceManifest.KnownAds) == 0 {
		return 0, errors.New("source ad catalog has no confirmed ads")
	}
	for _, known := range sourceManifest.KnownAds {
		if known.Classification != "confirmed-ad" {
			continue
		}
		if err := validateKnownAdCopy(sourceAdsDir, known); err != nil {
			return 0, fmt.Errorf("validate source ad %s: %w", known.SHA256, err)
		}
	}

	if err := ensureAdsDirectory(targetAdsDir); err != nil {
		return 0, err
	}
	targetManifestPath := filepath.Join(targetAdsDir, "restore-manifest.json")
	targetManifest, err := readRestoreManifest(targetManifestPath)
	if err != nil {
		return 0, fmt.Errorf("read destination ad catalog: %w", err)
	}
	knownByHash := make(map[string]int, len(targetManifest.KnownAds))
	for index, known := range targetManifest.KnownAds {
		knownByHash[known.SHA256] = index
	}

	copied := 0
	for _, known := range sourceManifest.KnownAds {
		if known.Classification != "confirmed-ad" {
			continue
		}
		contents, err := os.ReadFile(filepath.Join(sourceAdsDir, known.CopyPath))
		if err != nil {
			return copied, fmt.Errorf("read source ad %s for copy: %w", known.SHA256, err)
		}
		if int64(len(contents)) != known.ByteSize || imageSHA256(contents) != known.SHA256 {
			return copied, fmt.Errorf("source ad %s changed after validation", known.SHA256)
		}
		if index, exists := knownByHash[known.SHA256]; exists {
			if targetManifest.KnownAds[index].CopyPath != known.CopyPath {
				return copied, fmt.Errorf("destination already records ad %s under a different copy path", known.SHA256)
			}
			if err := ensureImageCopy(filepath.Join(targetAdsDir, known.CopyPath), contents, known.SHA256); err != nil {
				return copied, fmt.Errorf("verify destination ad %s: %w", known.SHA256, err)
			}
			continue
		}
		if err := ensureImageCopy(filepath.Join(targetAdsDir, known.CopyPath), contents, known.SHA256); err != nil {
			return copied, fmt.Errorf("copy destination ad %s: %w", known.SHA256, err)
		}
		targetManifest.KnownAds = append(targetManifest.KnownAds, known)
		knownByHash[known.SHA256] = len(targetManifest.KnownAds) - 1
		copied++
	}
	targetManifest.UpdatedAt = time.Now().UTC()
	if err := writeRestoreManifest(targetManifestPath, targetManifest); err != nil {
		return copied, fmt.Errorf("write destination ad catalog: %w", err)
	}
	return copied, nil
}

func validateKnownAdCopy(adsDir string, known knownAdImage) error {
	copyName, err := preservedAdCopyName(known.CopyPath)
	if err != nil {
		return err
	}
	if len(known.SHA256) != sha256.Size*2 || known.ByteSize <= 0 || known.ByteSize > 80<<20 {
		return errors.New("manifest has an invalid image hash or byte size")
	}
	if _, err := hex.DecodeString(known.SHA256); err != nil {
		return errors.New("manifest has an invalid image hash")
	}
	path := filepath.Join(adsDir, copyName)
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect preserved copy: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != known.ByteSize {
		return errors.New("preserved image type or byte size does not match the manifest")
	}
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open preserved copy: %w", err)
	}
	hash := sha256.New()
	_, readErr := io.Copy(hash, file)
	closeErr := file.Close()
	if readErr != nil {
		return fmt.Errorf("hash preserved copy: %w", readErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close preserved copy: %w", closeErr)
	}
	if hex.EncodeToString(hash.Sum(nil)) != known.SHA256 {
		return errors.New("preserved image hash does not match the manifest")
	}
	return nil
}

func seedImage(ctx context.Context, databasePath, adsDir, samplePath string) error {
	return seedImageWithMetadata(ctx, databasePath, adsDir, samplePath, defaultAdDescription, "user-provided image: "+filepath.Base(samplePath), defaultAdEvidence)
}

func seedImageWithMetadata(ctx context.Context, databasePath, adsDir, samplePath, description, source, evidence string) error {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(adsDir) == "" || strings.TrimSpace(samplePath) == "" {
		return errors.New("--database, --ads-dir, and --sample are required")
	}
	if strings.TrimSpace(description) == "" || strings.TrimSpace(evidence) == "" {
		return errors.New("--description and --evidence must be non-empty")
	}
	if strings.TrimSpace(source) == "" {
		source = "sample file: " + filepath.Base(samplePath)
	}
	info, err := os.Stat(samplePath)
	if err != nil {
		return fmt.Errorf("inspect sample image: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 80<<20 {
		return fmt.Errorf("sample image must be a non-empty regular file no larger than 80 MiB")
	}
	contents, err := os.ReadFile(samplePath)
	if err != nil {
		return fmt.Errorf("read sample image: %w", err)
	}
	signature, err := seedImageContentsWithMetadata(ctx, databasePath, adsDir, contents, description, source, evidence)
	if err != nil {
		return err
	}
	fmt.Printf("Registered confirmed ad image %s (%dx%d %s); preserved copy %s and updated %s\n", signature.SHA256, signature.Width, signature.Height, signature.Format, filepath.Join(adsDir, signature.CopyPath), filepath.Join(adsDir, "restore-manifest.json"))
	return nil
}

func seedImageContentsWithMetadata(ctx context.Context, databasePath, adsDir string, contents []byte, description, source, evidence string) (model.AdImageSignature, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(adsDir) == "" {
		return model.AdImageSignature{}, errors.New("--database and --ads-dir are required")
	}
	if len(contents) == 0 || len(contents) > 80<<20 {
		return model.AdImageSignature{}, errors.New("sample image bytes must be non-empty and no larger than 80 MiB")
	}
	if strings.TrimSpace(description) == "" || strings.TrimSpace(evidence) == "" {
		return model.AdImageSignature{}, errors.New("--description and --evidence must be non-empty")
	}
	if strings.TrimSpace(source) == "" {
		source = "sample image bytes"
	}
	signature, err := domain.ComputeImageSignature(contents)
	if err != nil {
		return model.AdImageSignature{}, fmt.Errorf("signature sample image: %w", err)
	}
	extension, err := imageFileExtension(signature.Format)
	if err != nil {
		return model.AdImageSignature{}, err
	}
	if err := ensureAdsDirectory(adsDir); err != nil {
		return model.AdImageSignature{}, err
	}
	manifestPath := filepath.Join(adsDir, "restore-manifest.json")
	manifest, err := readRestoreManifest(manifestPath)
	if err != nil {
		return model.AdImageSignature{}, err
	}
	copyName := "sha256-" + signature.SHA256 + extension
	copyPath := filepath.Join(adsDir, copyName)
	if err := ensureImageCopy(copyPath, contents, signature.SHA256); err != nil {
		return model.AdImageSignature{}, err
	}
	signature.Classification = "confirmed-ad"
	signature.Description = strings.TrimSpace(description)
	signature.Source = strings.TrimSpace(source)
	signature.CopyPath = copyName

	store, err := model.Open(databasePath)
	if err != nil {
		return model.AdImageSignature{}, fmt.Errorf("open ad image database: %w", err)
	}
	if err := store.SaveAdImageSignature(ctx, signature); err != nil {
		_ = store.Close()
		return model.AdImageSignature{}, err
	}
	if err := store.Close(); err != nil {
		return model.AdImageSignature{}, fmt.Errorf("close ad image database: %w", err)
	}

	now := time.Now().UTC()
	updated := knownAdImage{
		SHA256: signature.SHA256, ByteSize: signature.ByteSize,
		PerceptualAlgo: signature.PerceptualAlgo, PerceptualHash: signature.PerceptualHash,
		Width: signature.Width, Height: signature.Height, Format: signature.Format,
		Classification: signature.Classification, Description: signature.Description,
		Source: signature.Source, Evidence: strings.TrimSpace(evidence),
		CopyPath: copyName, RecordedAt: now,
	}
	replaced := false
	for index := range manifest.KnownAds {
		if manifest.KnownAds[index].SHA256 == signature.SHA256 {
			updated.RecordedAt = manifest.KnownAds[index].RecordedAt
			manifest.KnownAds[index] = updated
			replaced = true
			break
		}
	}
	if !replaced {
		manifest.KnownAds = append(manifest.KnownAds, updated)
	}
	manifest.UpdatedAt = now
	if err := writeRestoreManifest(manifestPath, manifest); err != nil {
		return model.AdImageSignature{}, err
	}
	return signature, nil
}

func seedReviewedVariants(ctx context.Context, databasePath, adsDir, sourceRoot, planPath string, apply bool) (int, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(adsDir) == "" || strings.TrimSpace(sourceRoot) == "" || strings.TrimSpace(planPath) == "" {
		return 0, errors.New("database, ad directory, source root, and reviewed variants plan are required")
	}
	root, err := canonicalSourceRoot(sourceRoot)
	if err != nil {
		return 0, fmt.Errorf("resolve reviewed archive root: %w", err)
	}
	planBytes, err := os.ReadFile(planPath)
	if err != nil {
		return 0, fmt.Errorf("read reviewed ad variants plan: %w", err)
	}
	var plan reviewedAdVariantsPlan
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		return 0, fmt.Errorf("decode reviewed ad variants plan: %w", err)
	}
	if plan.Version != 1 || strings.TrimSpace(plan.ReviewedAt) == "" || len(plan.Candidates) == 0 {
		return 0, errors.New("reviewed ad variants plan has an unsupported version or is incomplete")
	}
	plannedRoot, err := canonicalSourceRoot(plan.SourceRoot)
	if err != nil || plannedRoot != root {
		return 0, errors.New("reviewed ad variants plan source root does not match the requested Manga root")
	}

	verified := make([]verifiedReviewedAdVariant, 0, len(plan.Candidates))
	seenHashes := make(map[string]struct{}, len(plan.Candidates))
	familyCounts := map[string]int{"MangaBuddy": 0, "KS Group": 0}
	var preservedManifest restoreManifest
	preservedManifestLoaded := false
	for index, candidate := range plan.Candidates {
		if candidate.Classification != "confirmed-ad" {
			return 0, fmt.Errorf("candidate %d is not classified as a confirmed ad", index+1)
		}
		if _, ok := familyCounts[candidate.Family]; !ok {
			return 0, fmt.Errorf("candidate %d has unsupported ad family %q", index+1, candidate.Family)
		}
		if len(candidate.SHA256) != sha256.Size*2 {
			return 0, fmt.Errorf("candidate %d has an invalid image SHA-256", index+1)
		}
		if _, err := hex.DecodeString(candidate.SHA256); err != nil {
			return 0, fmt.Errorf("candidate %d has an invalid image SHA-256", index+1)
		}
		candidate.SHA256 = strings.ToLower(candidate.SHA256)
		if _, duplicate := seenHashes[candidate.SHA256]; duplicate {
			return 0, fmt.Errorf("reviewed plan repeats image hash %s", candidate.SHA256)
		}
		seenHashes[candidate.SHA256] = struct{}{}

		var contents []byte
		if candidate.PreservedCopyPath != "" {
			if !preservedManifestLoaded {
				preservedManifest, err = readRestoreManifest(filepath.Join(adsDir, "restore-manifest.json"))
				if err != nil {
					return 0, fmt.Errorf("read preserved reviewed-ad manifest: %w", err)
				}
				preservedManifestLoaded = true
			}
			contents, err = readReviewedPreservedAdCopy(adsDir, candidate, preservedManifest)
			if err != nil {
				return 0, fmt.Errorf("validate candidate %d preserved copy: %w", index+1, err)
			}
		} else {
			archivePath, err := resolveReviewedArchivePath(root, candidate.ArchivePath)
			if err != nil {
				return 0, fmt.Errorf("candidate %d archive path: %w", index+1, err)
			}
			info, err := os.Stat(archivePath)
			if err != nil {
				return 0, fmt.Errorf("inspect candidate %d archive: %w", index+1, err)
			}
			if !info.Mode().IsRegular() || info.Size() != candidate.ArchiveSize || info.ModTime().UnixNano() != candidate.ArchiveModTimeNS {
				return 0, fmt.Errorf("candidate %d archive changed since visual review: %s", index+1, archivePath)
			}
			archive, err := zip.OpenReader(archivePath)
			if err != nil {
				return 0, fmt.Errorf("open candidate %d archive: %w", index+1, err)
			}
			if candidate.EntryIndex < 0 || candidate.EntryIndex >= len(archive.File) {
				_ = archive.Close()
				return 0, fmt.Errorf("candidate %d entry index is outside the archive", index+1)
			}
			entry := archive.File[candidate.EntryIndex]
			if entry.Name != candidate.EntryName || entry.CRC32 != candidate.EntryCRC32 || entry.UncompressedSize64 != uint64(candidate.EntrySize) {
				_ = archive.Close()
				return 0, fmt.Errorf("candidate %d entry metadata changed since visual review", index+1)
			}
			contents, err = readReviewedArchiveEntry(entry)
			closeErr := archive.Close()
			if err != nil {
				return 0, fmt.Errorf("read candidate %d entry: %w", index+1, err)
			}
			if closeErr != nil {
				return 0, fmt.Errorf("close candidate %d archive: %w", index+1, closeErr)
			}
		}
		if imageSHA256(contents) != candidate.SHA256 {
			return 0, fmt.Errorf("candidate %d entry bytes do not match the visually reviewed image hash", index+1)
		}
		signature, err := domain.ComputeImageSignature(contents)
		if err != nil {
			return 0, fmt.Errorf("verify candidate %d image signature: %w", index+1, err)
		}
		if (candidate.Width > 0 && signature.Width != candidate.Width) || (candidate.Height > 0 && signature.Height != candidate.Height) || (candidate.Format != "" && signature.Format != candidate.Format) || (candidate.PerceptualHash != "" && signature.PerceptualHash != candidate.PerceptualHash) {
			return 0, fmt.Errorf("candidate %d image signature changed since visual review", index+1)
		}
		verified = append(verified, verifiedReviewedAdVariant{candidate: candidate, contents: contents})
		familyCounts[candidate.Family]++
	}
	if err := validateReviewedFamilySummary("MangaBuddy", plan.Review.MangaBuddy, familyCounts["MangaBuddy"]); err != nil {
		return 0, err
	}
	if err := validateReviewedFamilySummary("KS Group", plan.Review.KSGroup, familyCounts["KS Group"]); err != nil {
		return 0, err
	}
	if !apply {
		return len(verified), nil
	}
	if err := seedVerifiedReviewedVariants(ctx, databasePath, adsDir, root, planPath, plan, verified, familyCounts); err != nil {
		return 0, err
	}
	return len(verified), nil
}

func seedVerifiedReviewedVariants(ctx context.Context, databasePath, adsDir, root, planPath string, plan reviewedAdVariantsPlan, verified []verifiedReviewedAdVariant, familyCounts map[string]int) error {
	planAbsolute, err := filepath.Abs(planPath)
	if err != nil {
		return err
	}
	if err := ensureAdsDirectory(adsDir); err != nil {
		return err
	}
	manifestPath := filepath.Join(adsDir, "restore-manifest.json")
	manifest, err := readRestoreManifest(manifestPath)
	if err != nil {
		return fmt.Errorf("read ad restore manifest before reviewed seed: %w", err)
	}
	type preparedReviewedVariant struct {
		signature model.AdImageSignature
		known     knownAdImage
	}
	prepared := make([]preparedReviewedVariant, 0, len(verified))
	now := time.Now().UTC()
	for _, item := range verified {
		signature, err := domain.ComputeImageSignature(item.contents)
		if err != nil {
			return fmt.Errorf("sign reviewed ad variant %s: %w", item.candidate.SHA256, err)
		}
		if signature.SHA256 != item.candidate.SHA256 {
			return fmt.Errorf("reviewed ad variant %s changed before seeding", item.candidate.SHA256)
		}
		extension, err := imageFileExtension(signature.Format)
		if err != nil {
			return err
		}
		copyName := "sha256-" + signature.SHA256 + extension
		if err := ensureImageCopy(filepath.Join(adsDir, copyName), item.contents, signature.SHA256); err != nil {
			return fmt.Errorf("preserve reviewed ad variant %s: %w", signature.SHA256, err)
		}
		description := "MangaBuddy reader-site promotion banner, visually confirmed as advertisement."
		if item.candidate.Family == "KS Group" {
			description = "KS Group community and donation promotion page, visually confirmed as advertisement."
		}
		evidence := fmt.Sprintf("All %d unique %s near-signature images in the reviewed plan were inspected; %d were confirmed, with %d uncertain and %d false positives. Reviewed at %s. Plan: %s", familyCounts[item.candidate.Family], item.candidate.Family, familyCounts[item.candidate.Family], 0, 0, plan.ReviewedAt, planAbsolute)
		source := filepath.ToSlash(filepath.Join(root, filepath.FromSlash(item.candidate.ArchivePath))) + "!" + item.candidate.EntryName
		if item.candidate.PreservedCopyPath != "" {
			source = filepath.ToSlash(filepath.Join(adsDir, item.candidate.PreservedCopyPath)) + " (preserved from removed reviewed variant)"
		}
		signature.Classification = "confirmed-ad"
		signature.Description = description
		signature.Source = source
		signature.CopyPath = copyName
		known := knownAdImage{
			SHA256: signature.SHA256, ByteSize: signature.ByteSize,
			PerceptualAlgo: signature.PerceptualAlgo, PerceptualHash: signature.PerceptualHash,
			Width: signature.Width, Height: signature.Height, Format: signature.Format,
			Classification: signature.Classification, Description: signature.Description,
			Source: signature.Source, Evidence: evidence, CopyPath: copyName, RecordedAt: now,
		}
		prepared = append(prepared, preparedReviewedVariant{signature: signature, known: known})
	}

	store, err := model.Open(databasePath)
	if err != nil {
		return fmt.Errorf("open ad signature database: %w", err)
	}
	for _, item := range prepared {
		if err := store.SaveAdImageSignature(ctx, item.signature); err != nil {
			_ = store.Close()
			return fmt.Errorf("save reviewed ad signature %s: %w", item.signature.SHA256, err)
		}
	}
	if err := store.Close(); err != nil {
		return fmt.Errorf("close ad signature database: %w", err)
	}

	knownIndexes := make(map[string][]int, len(manifest.KnownAds))
	for index, known := range manifest.KnownAds {
		knownIndexes[strings.ToLower(known.SHA256)] = append(knownIndexes[strings.ToLower(known.SHA256)], index)
	}
	for _, item := range prepared {
		indexes := knownIndexes[item.known.SHA256]
		if len(indexes) == 0 {
			manifest.KnownAds = append(manifest.KnownAds, item.known)
			knownIndexes[item.known.SHA256] = []int{len(manifest.KnownAds) - 1}
			continue
		}
		for _, index := range indexes {
			item.known.RecordedAt = manifest.KnownAds[index].RecordedAt
			manifest.KnownAds[index] = item.known
		}
	}
	manifest.UpdatedAt = now
	if err := writeRestoreManifest(manifestPath, manifest); err != nil {
		return fmt.Errorf("write reviewed ad restore manifest: %w", err)
	}
	return nil
}

func rebuildReviewedVariantsPlan(sourceRoot, adsDir, inputPath, outputPath, reportPath string, checkedAt time.Time) (reviewedAdVariantsRevalidationReport, error) {
	var report reviewedAdVariantsRevalidationReport
	if strings.TrimSpace(sourceRoot) == "" || strings.TrimSpace(adsDir) == "" || strings.TrimSpace(inputPath) == "" || strings.TrimSpace(outputPath) == "" || strings.TrimSpace(reportPath) == "" {
		return report, errors.New("source root, ad directory, previous reviewed plan, rebuilt plan output, and revalidation report are required")
	}
	root, err := canonicalSourceRoot(sourceRoot)
	if err != nil {
		return report, fmt.Errorf("resolve current Manga root: %w", err)
	}
	inputAbsolute, err := filepath.Abs(inputPath)
	if err != nil {
		return report, fmt.Errorf("resolve previous reviewed plan: %w", err)
	}
	outputAbsolute, err := filepath.Abs(outputPath)
	if err != nil {
		return report, fmt.Errorf("resolve rebuilt plan output: %w", err)
	}
	reportAbsolute, err := filepath.Abs(reportPath)
	if err != nil {
		return report, fmt.Errorf("resolve revalidation report output: %w", err)
	}
	if outputAbsolute == inputAbsolute || reportAbsolute == inputAbsolute || outputAbsolute == reportAbsolute {
		return report, errors.New("input plan, rebuilt plan, and revalidation report must use different paths")
	}
	planBytes, err := os.ReadFile(inputAbsolute)
	if err != nil {
		return report, fmt.Errorf("read previous reviewed plan: %w", err)
	}
	var previous reviewedAdVariantsPlan
	if err := json.Unmarshal(planBytes, &previous); err != nil {
		return report, fmt.Errorf("decode previous reviewed plan: %w", err)
	}
	if previous.Version != 1 || strings.TrimSpace(previous.ReviewedAt) == "" || len(previous.Candidates) == 0 {
		return report, errors.New("previous reviewed plan has an unsupported version or is incomplete")
	}
	plannedRoot, err := canonicalSourceRoot(previous.SourceRoot)
	if err != nil || plannedRoot != root {
		return report, errors.New("previous reviewed plan source root does not match the current Manga root")
	}
	inputFamilies := map[string]int{"MangaBuddy": 0, "KS Group": 0}
	seenHashes := make(map[string]struct{}, len(previous.Candidates))
	for index, candidate := range previous.Candidates {
		if candidate.Classification != "confirmed-ad" {
			return report, fmt.Errorf("candidate %d is not classified as a confirmed ad", index+1)
		}
		if _, ok := inputFamilies[candidate.Family]; !ok {
			return report, fmt.Errorf("candidate %d has unsupported ad family %q", index+1, candidate.Family)
		}
		if len(candidate.SHA256) != sha256.Size*2 {
			return report, fmt.Errorf("candidate %d has an invalid image SHA-256", index+1)
		}
		if _, err := hex.DecodeString(candidate.SHA256); err != nil {
			return report, fmt.Errorf("candidate %d has an invalid image SHA-256", index+1)
		}
		candidate.SHA256 = strings.ToLower(candidate.SHA256)
		if _, duplicate := seenHashes[candidate.SHA256]; duplicate {
			return report, fmt.Errorf("previous reviewed plan repeats image hash %s", candidate.SHA256)
		}
		seenHashes[candidate.SHA256] = struct{}{}
		inputFamilies[candidate.Family]++
	}
	if err := validateReviewedFamilySummary("MangaBuddy", previous.Review.MangaBuddy, inputFamilies["MangaBuddy"]); err != nil {
		return report, err
	}
	if err := validateReviewedFamilySummary("KS Group", previous.Review.KSGroup, inputFamilies["KS Group"]); err != nil {
		return report, err
	}

	checkedAt = checkedAt.UTC()
	planSHA := imageSHA256(planBytes)
	rebuilt := previous
	rebuilt.SourceRoot = root
	rebuilt.Candidates = make([]reviewedAdVariantCandidate, 0, len(previous.Candidates))
	rebuilt.RevalidatedAt = checkedAt.Format(time.RFC3339Nano)
	rebuilt.RevalidatedFromSHA256 = planSHA
	revalidatedFamilies := map[string]int{"MangaBuddy": 0, "KS Group": 0}
	report = reviewedAdVariantsRevalidationReport{
		Version: 1, CheckedAt: checkedAt.Format(time.RFC3339Nano), SourceRoot: root,
		InputPlan: inputAbsolute, InputPlanSHA256: planSHA, OutputPlan: outputAbsolute,
		InputCandidates: len(previous.Candidates), Results: make([]reviewedAdVariantRevalidationResult, 0, len(previous.Candidates)),
	}
	preservedCopies, preservedCopyErrors := indexPreservedReviewedAdCopies(adsDir, seenHashes)
	for _, original := range previous.Candidates {
		candidate := original
		candidate.SHA256 = strings.ToLower(candidate.SHA256)
		refreshed, status, detail := revalidateReviewedAdCandidate(root, candidate)
		if status == "image-missing" || status == "archive-missing" {
			if preserved, ok := preservedCopies[candidate.SHA256]; ok {
				refreshed.PreservedCopyPath = preserved.CopyPath
				status = "preserved-copy"
				detail = fmt.Sprintf("current archive no longer contains the image; exact bytes were verified at %d preserved removal reference(s)", preserved.References)
			} else if err := preservedCopyErrors[candidate.SHA256]; err != "" {
				status = "blocked"
				detail = "current archive image is absent and preserved-copy verification failed: " + err
			}
		}
		result := reviewedAdVariantRevalidationResult{
			Family: candidate.Family, SHA256: candidate.SHA256,
			PreviousArchive: candidate.ArchivePath, Status: status, Detail: detail,
		}
		if status == "present" || status == "preserved-copy" {
			rebuilt.Candidates = append(rebuilt.Candidates, refreshed)
			revalidatedFamilies[candidate.Family]++
			if status == "present" {
				result.CurrentArchive = refreshed.ArchivePath
				result.EntryIndex = refreshed.EntryIndex
				result.EntryName = refreshed.EntryName
			} else {
				result.PreservedCopyPath = refreshed.PreservedCopyPath
				result.PreservedReferences = preservedCopies[candidate.SHA256].References
				report.Preserved++
			}
			report.Revalidated++
		} else if status == "image-missing" || status == "archive-missing" {
			report.Missing++
		} else {
			report.Blocked++
		}
		report.Results = append(report.Results, result)
	}
	rebuilt.Review.MangaBuddy.UniqueHashes = revalidatedFamilies["MangaBuddy"]
	rebuilt.Review.MangaBuddy.Confirmed = revalidatedFamilies["MangaBuddy"]
	rebuilt.Review.MangaBuddy.Uncertain = 0
	rebuilt.Review.MangaBuddy.FalsePositives = 0
	rebuilt.Review.KSGroup.UniqueHashes = revalidatedFamilies["KS Group"]
	rebuilt.Review.KSGroup.Confirmed = revalidatedFamilies["KS Group"]
	rebuilt.Review.KSGroup.Uncertain = 0
	rebuilt.Review.KSGroup.FalsePositives = 0

	if err := writeJSONExclusive(outputAbsolute, rebuilt); err != nil {
		return report, fmt.Errorf("write rebuilt review-only plan: %w", err)
	}
	if err := writeJSONExclusive(reportAbsolute, report); err != nil {
		_ = os.Remove(outputAbsolute)
		return report, fmt.Errorf("write revalidation evidence report: %w", err)
	}
	return report, nil
}

type preservedReviewedAdCopy struct {
	CopyPath   string
	References int
}

func indexPreservedReviewedAdCopies(adsDir string, candidateHashes map[string]struct{}) (map[string]preservedReviewedAdCopy, map[string]string) {
	verified := make(map[string]preservedReviewedAdCopy)
	copyErrors := make(map[string]string)
	manifest, err := readRestoreManifest(filepath.Join(adsDir, "restore-manifest.json"))
	if err != nil {
		for hash := range candidateHashes {
			copyErrors[hash] = fmt.Sprintf("read restore manifest: %v", err)
		}
		return verified, copyErrors
	}
	references := make(map[string]map[string]int)
	addReference := func(hash, copyPath string) {
		hash = strings.ToLower(hash)
		if _, wanted := candidateHashes[hash]; !wanted {
			return
		}
		if _, err := preservedAdCopyName(copyPath); err != nil {
			if copyErrors[hash] == "" {
				copyErrors[hash] = err.Error()
			}
			return
		}
		if references[hash] == nil {
			references[hash] = make(map[string]int)
		}
		references[hash][copyPath]++
	}
	for _, known := range manifest.KnownAds {
		if known.Classification == "confirmed-ad" {
			addReference(known.SHA256, known.CopyPath)
		}
	}
	for _, removed := range manifest.RemovedPages {
		addReference(removed.ImageSHA256, removed.CopyPath)
	}
	for hash, paths := range references {
		for copyPath, count := range paths {
			candidate := reviewedAdVariantCandidate{SHA256: hash, PreservedCopyPath: copyPath}
			if _, err := readReviewedPreservedAdCopy(adsDir, candidate, manifest); err != nil {
				if copyErrors[hash] == "" {
					copyErrors[hash] = fmt.Sprintf("verify %s: %v", copyPath, err)
				}
				continue
			}
			previous, exists := verified[hash]
			if !exists || copyPath < previous.CopyPath {
				verified[hash] = preservedReviewedAdCopy{CopyPath: copyPath, References: count}
			}
		}
	}
	return verified, copyErrors
}

func readReviewedPreservedAdCopy(adsDir string, candidate reviewedAdVariantCandidate, manifest restoreManifest) ([]byte, error) {
	copyName, err := preservedAdCopyName(candidate.PreservedCopyPath)
	if err != nil {
		return nil, err
	}
	listed := false
	for _, known := range manifest.KnownAds {
		if known.Classification == "confirmed-ad" && strings.EqualFold(known.SHA256, candidate.SHA256) && known.CopyPath == copyName {
			if err := validateKnownAdCopy(adsDir, known); err != nil {
				return nil, fmt.Errorf("validate known-ad copy: %w", err)
			}
			listed = true
			break
		}
	}
	if !listed {
		for _, removed := range manifest.RemovedPages {
			if strings.EqualFold(removed.ImageSHA256, candidate.SHA256) && removed.CopyPath == copyName {
				if err := validateRemovedAdCopy(adsDir, removed); err != nil {
					return nil, fmt.Errorf("validate removed-page copy: %w", err)
				}
				listed = true
				break
			}
		}
	}
	if !listed {
		return nil, errors.New("preserved copy is not referenced by the restore manifest for this image hash")
	}
	contents, err := os.ReadFile(filepath.Join(adsDir, copyName))
	if err != nil {
		return nil, fmt.Errorf("read preserved image copy: %w", err)
	}
	if imageSHA256(contents) != strings.ToLower(candidate.SHA256) {
		return nil, errors.New("preserved image bytes do not match the reviewed image hash")
	}
	if _, err := domain.ComputeImageSignature(contents); err != nil {
		return nil, fmt.Errorf("decode preserved reviewed image: %w", err)
	}
	return contents, nil
}

func revalidateReviewedAdCandidate(root string, candidate reviewedAdVariantCandidate) (reviewedAdVariantCandidate, string, string) {
	archivePath, err := resolveReviewedArchivePath(root, candidate.ArchivePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return candidate, "archive-missing", err.Error()
		}
		return candidate, "blocked", fmt.Sprintf("resolve reviewed archive path: %v", err)
	}
	info, err := os.Stat(archivePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return candidate, "archive-missing", err.Error()
		}
		return candidate, "blocked", fmt.Sprintf("stat current archive: %v", err)
	}
	if !info.Mode().IsRegular() {
		return candidate, "blocked", "current archive is not a regular file"
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return candidate, "blocked", fmt.Sprintf("open current archive: %v", err)
	}
	defer archive.Close()
	var unreadableEntry string
	matchCount := 0
	for index, entry := range archive.File {
		if entry.FileInfo().IsDir() || entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > 80<<20 {
			continue
		}
		contents, err := readReviewedArchiveEntry(entry)
		if err != nil {
			if unreadableEntry == "" {
				unreadableEntry = fmt.Sprintf("entry %d %q: %v", index, entry.Name, err)
			}
			continue
		}
		if imageSHA256(contents) != candidate.SHA256 {
			continue
		}
		matchCount++
		if matchCount > 1 {
			continue
		}
		signature, err := domain.ComputeImageSignature(contents)
		if err != nil {
			return candidate, "blocked", fmt.Sprintf("current image signature failed: %v", err)
		}
		if (candidate.Width > 0 && signature.Width != candidate.Width) || (candidate.Height > 0 && signature.Height != candidate.Height) || (candidate.Format != "" && signature.Format != candidate.Format) || (candidate.PerceptualHash != "" && signature.PerceptualHash != candidate.PerceptualHash) {
			return candidate, "blocked", "the exact reviewed image hash has inconsistent stored signature metadata"
		}
		candidate.ArchiveSize = info.Size()
		candidate.ArchiveModTimeNS = info.ModTime().UnixNano()
		candidate.EntryIndex = index
		candidate.EntryName = entry.Name
		candidate.EntryCRC32 = entry.CRC32
		candidate.EntrySize = int64(entry.UncompressedSize64)
		candidate.Width = signature.Width
		candidate.Height = signature.Height
		candidate.Format = signature.Format
		candidate.PerceptualHash = signature.PerceptualHash
	}
	if matchCount > 0 {
		return candidate, "present", fmt.Sprintf("exact reviewed image hash found %d time(s) in the current archive", matchCount)
	}
	if unreadableEntry != "" {
		return candidate, "blocked", "could not prove the image absent because an archive entry could not be read: " + unreadableEntry
	}
	return candidate, "image-missing", "exact reviewed image hash is not present in the current archive"
}

func writeJSONExclusive(path string, value any) error {
	parent := filepath.Dir(path)
	info, err := os.Stat(parent)
	if err != nil {
		return fmt.Errorf("inspect output directory: %w", err)
	}
	if !info.IsDir() {
		return errors.New("output parent is not a directory")
	}
	contents, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON output: %w", err)
	}
	contents = append(contents, '\n')
	temporary, err := os.CreateTemp(parent, ".manga-ad-revalidation-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary JSON output: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}()
	if err := temporary.Chmod(0o600); err != nil {
		return fmt.Errorf("set JSON output permissions: %w", err)
	}
	if _, err := temporary.Write(contents); err != nil {
		return fmt.Errorf("write JSON output: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("sync JSON output: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close JSON output: %w", err)
	}
	if err := os.Link(temporaryPath, path); err != nil {
		return fmt.Errorf("publish JSON output without overwriting: %w", err)
	}
	if err := os.Remove(temporaryPath); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("remove temporary JSON output: %w", err)
	}
	if err := syncDirectory(parent); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("sync JSON output directory: %w", err)
	}
	return nil
}

func validateReviewedFamilySummary(family string, summary reviewedAdFamilySummary, candidates int) error {
	if summary.UniqueHashes != candidates || summary.Confirmed != candidates || summary.Uncertain != 0 || summary.FalsePositives != 0 {
		return fmt.Errorf("review summary for %s does not match its exact confirmed candidates", family)
	}
	return nil
}

func canonicalSourceRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("path is empty")
	}
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("path is not a directory")
	}
	return resolved, nil
}

func resolveReviewedArchivePath(root, relative string) (string, error) {
	if strings.TrimSpace(relative) == "" || filepath.IsAbs(relative) || strings.Contains(relative, "\\") {
		return "", errors.New("archive path must be a clean relative path")
	}
	cleaned := filepath.Clean(filepath.FromSlash(relative))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || filepath.ToSlash(cleaned) != relative {
		return "", errors.New("archive path must stay inside the reviewed Manga root")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, cleaned))
	if err != nil {
		return "", err
	}
	withinRoot, err := filepath.Rel(root, resolved)
	if err != nil || withinRoot == ".." || strings.HasPrefix(withinRoot, ".."+string(filepath.Separator)) || filepath.IsAbs(withinRoot) {
		return "", errors.New("archive path resolves outside the reviewed Manga root")
	}
	return resolved, nil
}

func readReviewedArchiveEntry(entry *zip.File) ([]byte, error) {
	if entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > 80<<20 {
		return nil, errors.New("reviewed archive entry must be non-empty and no larger than 80 MiB")
	}
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	contents, readErr := io.ReadAll(io.LimitReader(reader, 80<<20+1))
	closeErr := reader.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if uint64(len(contents)) != entry.UncompressedSize64 {
		return nil, errors.New("reviewed archive entry size differs from its ZIP header")
	}
	return contents, nil
}

func imageFileExtension(format string) (string, error) {
	switch strings.ToLower(format) {
	case "jpeg":
		return ".jpg", nil
	case "png":
		return ".png", nil
	case "gif":
		return ".gif", nil
	case "webp":
		return ".webp", nil
	case "bmp":
		return ".bmp", nil
	case "tiff":
		return ".tif", nil
	default:
		return "", fmt.Errorf("unsupported sample image format %q", format)
	}
}

func ensureAdsDirectory(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("advertisement archive path is not a directory: %s", path)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect advertisement archive directory: %w", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("create advertisement archive directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("verify advertisement archive directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("advertisement archive path is not a directory: %s", path)
	}
	return nil
}

func ensureImageCopy(path string, contents []byte, expectedSHA256 string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("ad image copy path is not a regular file: %s", path)
		}
		stored, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read existing ad image copy: %w", err)
		}
		if imageSHA256(stored) != expectedSHA256 {
			return fmt.Errorf("existing ad image copy has a different SHA-256: %s", path)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect ad image copy path: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return ensureImageCopy(path, contents, expectedSHA256)
	}
	if err != nil {
		return fmt.Errorf("create ad image copy without overwriting: %w", err)
	}
	complete := false
	defer func() {
		_ = file.Close()
		if !complete {
			_ = os.Remove(path)
		}
	}()
	if err := file.Chmod(0o644); err != nil {
		return fmt.Errorf("set ad image copy mode: %w", err)
	}
	written, err := file.Write(contents)
	if err != nil {
		return fmt.Errorf("write ad image copy: %w", err)
	}
	if written != len(contents) {
		return fmt.Errorf("write ad image copy: wrote %d of %d bytes", written, len(contents))
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync ad image copy: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close ad image copy: %w", err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("verify ad image copy: %w", err)
	}
	if imageSHA256(stored) != expectedSHA256 {
		return fmt.Errorf("written ad image copy has a different SHA-256: %s", path)
	}
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync ad image copy directory: %w", err)
	}
	complete = true
	return nil
}

func readRestoreManifest(path string) (restoreManifest, error) {
	manifest := restoreManifest{FormatVersion: restoreManifestVersion, KnownAds: []knownAdImage{}, RemovedPages: []model.AdImageRemovedPage{}}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return manifest, nil
	}
	if err != nil {
		return restoreManifest{}, fmt.Errorf("inspect restore manifest: %w", err)
	}
	if !info.Mode().IsRegular() {
		return restoreManifest{}, fmt.Errorf("restore manifest is not a regular file: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return restoreManifest{}, fmt.Errorf("read restore manifest: %w", err)
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return restoreManifest{}, fmt.Errorf("decode restore manifest: %w", err)
	}
	if manifest.FormatVersion != restoreManifestVersion {
		return restoreManifest{}, fmt.Errorf("unsupported restore manifest version %d", manifest.FormatVersion)
	}
	if manifest.KnownAds == nil {
		manifest.KnownAds = []knownAdImage{}
	}
	if manifest.RemovedPages == nil {
		manifest.RemovedPages = []model.AdImageRemovedPage{}
	}
	return manifest, nil
}

func writeRestoreManifest(path string, manifest restoreManifest) error {
	contents, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode restore manifest: %w", err)
	}
	contents = append(contents, '\n')
	file, err := os.CreateTemp(filepath.Dir(path), ".restore-manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary restore manifest: %w", err)
	}
	temporary := file.Name()
	defer func() {
		_ = file.Close()
		_ = os.Remove(temporary)
	}()
	if err := file.Chmod(0o644); err != nil {
		return fmt.Errorf("set restore manifest mode: %w", err)
	}
	if _, err := file.Write(contents); err != nil {
		return fmt.Errorf("write restore manifest: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync restore manifest: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close restore manifest: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("publish restore manifest: %w", err)
	}
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync restore manifest directory: %w", err)
	}
	return nil
}

func imageSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
