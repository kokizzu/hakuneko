package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

const reviewedCleanupPlanType = "visual-review-confirmed-perceptual-ad-removal"

type reviewedCleanupEvidenceFile struct {
	Path          string `json:"path"`
	SHA256        string `json:"sha256"`
	CandidateRows int    `json:"candidateRows"`
	ConfirmedRows int    `json:"confirmedRows"`
	AmbiguousRows int    `json:"ambiguousRows"`
	NonAdRows     int    `json:"nonAdRows"`
}

type reviewedCleanupDecision struct {
	SHA256       string `json:"sha256"`
	Decision     string `json:"decision"`
	EvidenceFile string `json:"evidenceFile"`
	EvidenceLine int    `json:"evidenceLine"`
	EvidenceRow  string `json:"evidenceRow"`
	Occurrences  int    `json:"occurrences"`
}

type reviewedCleanupSummary struct {
	CandidateHashes       int `json:"candidateHashes"`
	ConfirmedHashes       int `json:"confirmedHashes"`
	AmbiguousExcluded     int `json:"ambiguousExcluded"`
	NonAdExcluded         int `json:"nonAdExcluded"`
	SelectedOccurrences   int `json:"selectedOccurrences"`
	AffectedArchives      int `json:"affectedArchives"`
	BlockedAdOnlyArchives int `json:"blockedAdOnlyArchives"`
	UnmatchedHashes       int `json:"unmatchedHashes"`
}

type reviewedCleanupPlan struct {
	Version                  int                           `json:"version"`
	PlanType                 string                        `json:"planType"`
	Root                     string                        `json:"root"`
	InventoryPath            string                        `json:"inventoryPath"`
	InventorySHA256          string                        `json:"inventorySha256"`
	ConfirmedAdCatalogSHA256 string                        `json:"confirmedAdCatalogSha256"`
	ReviewedSelectionSHA256  string                        `json:"reviewedSelectionSha256"`
	ReviewEvidenceFiles      []reviewedCleanupEvidenceFile `json:"reviewEvidenceFiles"`
	Summary                  reviewedCleanupSummary        `json:"summary"`
	SelectedSHA256           []string                      `json:"selectedSha256"`
	ExcludedAmbiguousSHA256  []string                      `json:"excludedAmbiguousSha256"`
	ExcludedNonAdSHA256      []string                      `json:"excludedNonAdSha256"`
	UnmatchedSHA256          []string                      `json:"unmatchedSha256"`
	CandidateReviews         []reviewedCleanupDecision     `json:"candidateReviews"`
	Items                    []reviewedCleanupArchive      `json:"items"`
	BlockedItems             []reviewedCleanupArchive      `json:"blockedItems"`
}

type reviewedCleanupArchive struct {
	ArchivePath      string                 `json:"archivePath"`
	ArchiveSHA256    string                 `json:"archiveSha256"`
	ArchiveBytes     int64                  `json:"archiveBytes"`
	ArchiveModTimeNS int64                  `json:"archiveModTimeNs"`
	Matches          []reviewedCleanupMatch `json:"matches"`
}

type reviewedCleanupMatch struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	CRC32    uint32 `json:"crc32"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	CopyPath string `json:"copyPath"`
}

type reviewedCleanupInventory struct {
	Version                  int    `json:"version"`
	Root                     string `json:"root"`
	Complete                 bool   `json:"complete"`
	ConfirmedAdCatalogSHA256 string `json:"confirmedAdCatalogSha256"`
}

type reviewedCleanupSeedSummary struct {
	ConfirmedHashes   int `json:"confirmedHashes"`
	AmbiguousExcluded int `json:"ambiguousExcluded"`
	Occurrences       int `json:"occurrences"`
	CopiesCreated     int `json:"copiesCreated"`
}

type reviewedCleanupSource struct {
	archivePath  string
	archiveSHA   string
	archiveSize  int64
	archiveMtime int64
	match        reviewedCleanupMatch
	decision     reviewedCleanupDecision
	signature    model.AdImageSignature
}

func seedReviewedCleanupPlan(ctx context.Context, databasePath, adsDir, sourceRoot, planPath string, apply bool, expectedConfirmed, expectedAmbiguous int) (reviewedCleanupSeedSummary, error) {
	var summary reviewedCleanupSeedSummary
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(adsDir) == "" || strings.TrimSpace(sourceRoot) == "" || strings.TrimSpace(planPath) == "" {
		return summary, errors.New("database, _ads directory, source root, and reviewed cleanup plan are required")
	}
	if expectedConfirmed < 1 || expectedAmbiguous < 0 {
		return summary, errors.New("expected confirmed and ambiguous counts are invalid")
	}
	root, err := canonicalSourceRoot(sourceRoot)
	if err != nil {
		return summary, fmt.Errorf("resolve reviewed archive root: %w", err)
	}
	adsAbsolute, err := filepath.Abs(adsDir)
	if err != nil {
		return summary, err
	}
	if filepath.Clean(adsAbsolute) != filepath.Join(root, "_ads") {
		return summary, errors.New("reviewed cleanup catalog must be the _ads directory under the reviewed Manga root")
	}

	planBytes, err := os.ReadFile(planPath)
	if err != nil {
		return summary, fmt.Errorf("read reviewed cleanup plan: %w", err)
	}
	var plan reviewedCleanupPlan
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		return summary, fmt.Errorf("decode reviewed cleanup plan: %w", err)
	}
	if plan.Version != 1 || plan.PlanType != reviewedCleanupPlanType {
		return summary, errors.New("unsupported reviewed cleanup plan version or type")
	}
	plannedRoot, err := canonicalSourceRoot(plan.Root)
	if err != nil || plannedRoot != root {
		return summary, errors.New("reviewed cleanup plan source root does not match the requested Manga root")
	}
	planDir, err := filepath.Abs(filepath.Dir(planPath))
	if err != nil {
		return summary, err
	}
	if err := validateReviewedCleanupEvidence(planDir, plan); err != nil {
		return summary, err
	}
	if err := validateReviewedCleanupInventory(planDir, root, plan); err != nil {
		return summary, err
	}

	store, err := model.OpenExisting(databasePath)
	if err != nil {
		return summary, fmt.Errorf("open ad signature database: %w", err)
	}
	ads, err := store.ListAdImageSignatures(ctx, "confirmed-ad")
	if err != nil {
		_ = store.Close()
		return summary, fmt.Errorf("read confirmed ad catalog: %w", err)
	}
	catalogFingerprint := confirmedAdCatalogFingerprint(ads)
	if err := store.Close(); err != nil {
		return summary, fmt.Errorf("close ad signature database: %w", err)
	}

	sources, summary, err := validateReviewedCleanupSelection(root, plan, expectedConfirmed, expectedAmbiguous)
	if err != nil {
		return reviewedCleanupSeedSummary{}, err
	}
	if catalogFingerprint != plan.ConfirmedAdCatalogSHA256 {
		if err := validateIdempotentReviewedCleanupCatalog(ads, sources, plan.ConfirmedAdCatalogSHA256); err != nil {
			return reviewedCleanupSeedSummary{}, err
		}
	}
	if !apply {
		return summary, nil
	}
	return seedValidatedReviewedCleanup(ctx, databasePath, adsAbsolute, planPath, plan, sources, summary)
}

func validateIdempotentReviewedCleanupCatalog(current []model.AdImageSignature, sources []reviewedCleanupSource, expectedBase string) error {
	selected := make(map[string]reviewedCleanupSource, len(sources))
	for _, source := range sources {
		selected[source.signature.SHA256] = source
	}
	remaining := make([]model.AdImageSignature, 0, len(current))
	found := make(map[string]struct{}, len(selected))
	for _, signature := range current {
		source, isSelected := selected[signature.SHA256]
		if !isSelected {
			remaining = append(remaining, signature)
			continue
		}
		extension, err := imageFileExtension(source.signature.Format)
		if err != nil {
			return err
		}
		if signature.Classification != "confirmed-ad" || signature.ByteSize != source.signature.ByteSize || signature.PerceptualAlgo != source.signature.PerceptualAlgo || signature.PerceptualHash != source.signature.PerceptualHash || signature.Width != source.signature.Width || signature.Height != source.signature.Height || signature.Format != source.signature.Format || signature.CopyPath != "sha256-"+source.signature.SHA256+extension {
			return fmt.Errorf("confirmed-ad catalog entry %s differs from the reviewed image", signature.SHA256)
		}
		found[signature.SHA256] = struct{}{}
	}
	if len(found) != len(selected) || confirmedAdCatalogFingerprint(remaining) != expectedBase {
		return errors.New("confirmed-ad catalog changed since the visual-review inventory; refresh inventory and rebuild the reviewed plan")
	}
	return nil
}

func validateReviewedCleanupEvidence(planDir string, plan reviewedCleanupPlan) error {
	if len(plan.ReviewEvidenceFiles) == 0 || len(plan.CandidateReviews) == 0 {
		return errors.New("reviewed cleanup plan has no visual-review evidence")
	}
	evidence := make(map[string]reviewedCleanupEvidenceFile, len(plan.ReviewEvidenceFiles))
	for _, file := range plan.ReviewEvidenceFiles {
		path, err := resolvePlanEvidencePath(planDir, file.Path)
		if err != nil {
			return fmt.Errorf("review evidence path: %w", err)
		}
		if _, duplicate := evidence[path]; duplicate {
			return fmt.Errorf("reviewed cleanup plan repeats evidence file %s", path)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("review evidence file is unavailable or not regular: %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read review evidence %s: %w", path, err)
		}
		if imageSHA256(data) != strings.ToLower(file.SHA256) {
			return fmt.Errorf("visual-review evidence changed since plan creation: %s", path)
		}
		evidence[path] = file
	}
	for index, candidate := range plan.CandidateReviews {
		path, err := resolvePlanEvidencePath(planDir, candidate.EvidenceFile)
		if err != nil {
			return fmt.Errorf("candidate %d evidence path: %w", index+1, err)
		}
		if _, ok := evidence[path]; !ok || candidate.EvidenceLine < 1 {
			return fmt.Errorf("candidate %d does not reference a listed evidence row", index+1)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if candidate.EvidenceLine > len(lines) {
			return fmt.Errorf("candidate %d visual-review row does not match its hash-bound evidence file", index+1)
		}
		line := strings.TrimSpace(lines[candidate.EvidenceLine-1])
		if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
			return fmt.Errorf("candidate %d visual-review row is not a Markdown table row", index+1)
		}
		cells := strings.Split(line, "|")
		if len(cells) < 3 {
			return fmt.Errorf("candidate %d visual-review row has too few cells", index+1)
		}
		row := strings.Join(cells[1:len(cells)-1], " | ")
		reviewedRow := candidate.EvidenceRow
		if row != reviewedRow || !strings.Contains(strings.ToLower(reviewedRow), strings.ToLower(candidate.SHA256)) {
			return fmt.Errorf("candidate %d visual-review row does not match its hash-bound evidence file", index+1)
		}
	}
	return nil
}

func resolvePlanEvidencePath(planDir, evidencePath string) (string, error) {
	if strings.TrimSpace(evidencePath) == "" {
		return "", errors.New("evidence path is empty")
	}
	absolute, err := filepath.Abs(evidencePath)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(planDir, absolute)
	if err != nil || filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("evidence path is outside the reviewed plan directory")
	}
	return absolute, nil
}

func validateReviewedCleanupInventory(planDir, root string, plan reviewedCleanupPlan) error {
	inventoryPath, err := resolvePlanEvidencePath(planDir, plan.InventoryPath)
	if err != nil {
		return fmt.Errorf("reviewed inventory path: %w", err)
	}
	data, err := os.ReadFile(inventoryPath)
	if err != nil {
		return fmt.Errorf("read reviewed inventory: %w", err)
	}
	if imageSHA256(data) != strings.ToLower(plan.InventorySHA256) {
		return errors.New("reviewed inventory changed since the cleanup plan was created")
	}
	var inventory reviewedCleanupInventory
	if err := json.Unmarshal(data, &inventory); err != nil {
		return fmt.Errorf("decode reviewed inventory: %w", err)
	}
	inventoryRoot, err := canonicalSourceRoot(inventory.Root)
	if err != nil || !inventory.Complete || inventory.Version != 1 || inventoryRoot != root || inventory.ConfirmedAdCatalogSHA256 != plan.ConfirmedAdCatalogSHA256 {
		return errors.New("reviewed inventory is incomplete or its root/catalog does not match the reviewed cleanup plan")
	}
	return nil
}

func validateReviewedCleanupSelection(root string, plan reviewedCleanupPlan, expectedConfirmed, expectedAmbiguous int) ([]reviewedCleanupSource, reviewedCleanupSeedSummary, error) {
	var summary reviewedCleanupSeedSummary
	if plan.Summary.ConfirmedHashes != expectedConfirmed || plan.Summary.AmbiguousExcluded != expectedAmbiguous || plan.Summary.CandidateHashes != expectedConfirmed+expectedAmbiguous || plan.Summary.NonAdExcluded != 0 || plan.Summary.UnmatchedHashes != 0 {
		return nil, summary, fmt.Errorf("reviewed cleanup counts are confirmed=%d ambiguous=%d candidates=%d non-ad=%d unmatched=%d; expected confirmed=%d ambiguous=%d", plan.Summary.ConfirmedHashes, plan.Summary.AmbiguousExcluded, plan.Summary.CandidateHashes, plan.Summary.NonAdExcluded, plan.Summary.UnmatchedHashes, expectedConfirmed, expectedAmbiguous)
	}
	if len(plan.SelectedSHA256) != expectedConfirmed || len(plan.ExcludedAmbiguousSHA256) != expectedAmbiguous || len(plan.ExcludedNonAdSHA256) != plan.Summary.NonAdExcluded || len(plan.CandidateReviews) != plan.Summary.CandidateHashes || len(plan.Items) != plan.Summary.AffectedArchives || len(plan.BlockedItems) != plan.Summary.BlockedAdOnlyArchives {
		return nil, summary, errors.New("reviewed cleanup lists do not match their summary counts")
	}
	selected := make(map[string]reviewedCleanupDecision, expectedConfirmed)
	ambiguous := make(map[string]struct{}, expectedAmbiguous)
	reviewByHash := make(map[string]reviewedCleanupDecision, len(plan.CandidateReviews))
	for _, decision := range plan.CandidateReviews {
		hash := strings.ToLower(decision.SHA256)
		if !validSHA256(hash) || decision.Occurrences < 0 {
			return nil, summary, errors.New("reviewed cleanup plan contains an invalid candidate hash or occurrence count")
		}
		if _, duplicate := reviewByHash[hash]; duplicate {
			return nil, summary, fmt.Errorf("reviewed cleanup plan repeats candidate hash %s", hash)
		}
		reviewByHash[hash] = decision
		switch decision.Decision {
		case "confirmed-ad":
			selected[hash] = decision
		case "ambiguous":
			ambiguous[hash] = struct{}{}
		case "non-ad":
		default:
			return nil, summary, fmt.Errorf("unsupported reviewed decision %q", decision.Decision)
		}
	}
	if err := validateHashList(plan.SelectedSHA256, selected, "confirmed-ad"); err != nil {
		return nil, summary, err
	}
	if err := validateHashSet(plan.ExcludedAmbiguousSHA256, ambiguous, "ambiguous"); err != nil {
		return nil, summary, err
	}
	if len(plan.ExcludedNonAdSHA256) != 0 {
		return nil, summary, errors.New("reviewed cleanup plan unexpectedly contains non-ad selections")
	}

	occurrences := make(map[string]int, len(selected))
	sourcesByHash := make(map[string]reviewedCleanupSource, len(selected))
	seenEntries := make(map[string]struct{}, plan.Summary.SelectedOccurrences)
	archiveOccurrences := 0
	for _, archive := range append(append([]reviewedCleanupArchive{}, plan.Items...), plan.BlockedItems...) {
		if len(archive.Matches) == 0 {
			return nil, summary, errors.New("reviewed cleanup archive has no selected image matches")
		}
		for _, match := range archive.Matches {
			hash := strings.ToLower(match.SHA256)
			decision, ok := selected[hash]
			if !ok {
				if _, isAmbiguous := ambiguous[hash]; isAmbiguous {
					return nil, summary, errors.New("ambiguous review hash appears in the confirmed cleanup selection")
				}
				return nil, summary, errors.New("cleanup occurrence is not bound to a confirmed review hash")
			}
			if match.Index < 0 || match.Name == "" || match.Size < 1 || !validSHA256(hash) {
				return nil, summary, errors.New("reviewed cleanup plan contains an invalid archive entry")
			}
			key := archive.ArchivePath + "\x00" + fmt.Sprint(match.Index)
			if _, duplicate := seenEntries[key]; duplicate {
				return nil, summary, errors.New("reviewed cleanup plan repeats an archive entry")
			}
			seenEntries[key] = struct{}{}
			archiveOccurrences++
			occurrences[hash]++
			if _, exists := sourcesByHash[hash]; !exists {
				sourcesByHash[hash] = reviewedCleanupSource{
					archivePath: archive.ArchivePath, archiveSHA: strings.ToLower(archive.ArchiveSHA256), archiveSize: archive.ArchiveBytes,
					archiveMtime: archive.ArchiveModTimeNS, match: match, decision: decision,
				}
			}
		}
	}
	if archiveOccurrences != plan.Summary.SelectedOccurrences {
		return nil, summary, fmt.Errorf("reviewed cleanup plan contains %d matches; summary says %d", archiveOccurrences, plan.Summary.SelectedOccurrences)
	}
	for hash, decision := range selected {
		if occurrences[hash] == 0 || occurrences[hash] != decision.Occurrences {
			return nil, summary, fmt.Errorf("reviewed hash %s has %d planned occurrences; evidence says %d", hash, occurrences[hash], decision.Occurrences)
		}
	}

	ordered := make([]string, 0, len(selected))
	for hash := range selected {
		ordered = append(ordered, hash)
	}
	sort.Strings(ordered)
	sources := make([]reviewedCleanupSource, 0, len(ordered))
	verifiedArchives := make(map[string]struct{})
	for _, hash := range ordered {
		source := sourcesByHash[hash]
		archivePath, err := resolveCleanupArchive(root, source.archivePath)
		if err != nil {
			return nil, summary, fmt.Errorf("confirmed hash %s archive path: %w", hash, err)
		}
		info, err := os.Stat(archivePath)
		if err != nil || !info.Mode().IsRegular() || info.Size() != source.archiveSize || info.ModTime().UnixNano() != source.archiveMtime {
			return nil, summary, fmt.Errorf("confirmed hash %s archive changed since review: %s", hash, archivePath)
		}
		if _, checked := verifiedArchives[archivePath]; !checked {
			archiveHash, err := fileSHA256ForCatalog(archivePath)
			if err != nil || archiveHash != source.archiveSHA {
				return nil, summary, fmt.Errorf("confirmed hash %s archive SHA-256 no longer matches the reviewed plan: %s", hash, archivePath)
			}
			verifiedArchives[archivePath] = struct{}{}
		}
		archive, err := zip.OpenReader(archivePath)
		if err != nil {
			return nil, summary, fmt.Errorf("open confirmed ad source archive %s: %w", archivePath, err)
		}
		if source.match.Index >= len(archive.File) {
			_ = archive.Close()
			return nil, summary, fmt.Errorf("confirmed ad source entry index is outside %s", archivePath)
		}
		entry := archive.File[source.match.Index]
		if entry.Name != source.match.Name || entry.CRC32 != source.match.CRC32 || entry.UncompressedSize64 != uint64(source.match.Size) {
			_ = archive.Close()
			return nil, summary, fmt.Errorf("confirmed ad source entry metadata changed in %s", archivePath)
		}
		contents, err := readReviewedArchiveEntry(entry)
		closeErr := archive.Close()
		if err != nil || closeErr != nil {
			return nil, summary, fmt.Errorf("read confirmed ad source entry in %s: %w", archivePath, errors.Join(err, closeErr))
		}
		if imageSHA256(contents) != hash {
			return nil, summary, fmt.Errorf("confirmed ad source entry bytes do not match reviewed hash %s", hash)
		}
		signature, err := domain.ComputeImageSignature(contents)
		if err != nil {
			return nil, summary, fmt.Errorf("compute signature for confirmed ad %s: %w", hash, err)
		}
		extension, err := imageFileExtension(signature.Format)
		if err != nil {
			return nil, summary, err
		}
		if source.match.CopyPath != "sha256-"+signature.SHA256+extension {
			return nil, summary, fmt.Errorf("confirmed hash %s has a noncanonical or mismatched _ads copy path", hash)
		}
		source.archivePath = archivePath
		source.signature = signature
		sources = append(sources, source)
	}
	summary = reviewedCleanupSeedSummary{
		ConfirmedHashes: len(sources), AmbiguousExcluded: len(ambiguous),
		Occurrences: archiveOccurrences,
	}
	return sources, summary, nil
}

func validateHashList(values []string, expected map[string]reviewedCleanupDecision, decision string) error {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		hash := strings.ToLower(value)
		review, ok := expected[hash]
		if !validSHA256(hash) || !ok || review.Decision != decision {
			return fmt.Errorf("reviewed cleanup hash list contains an unverified %s hash", decision)
		}
		if _, duplicate := seen[hash]; duplicate {
			return fmt.Errorf("reviewed cleanup hash list repeats %s", hash)
		}
		seen[hash] = struct{}{}
	}
	if len(seen) != len(expected) {
		return fmt.Errorf("reviewed cleanup hash list has %d values, expected %d", len(seen), len(expected))
	}
	return nil
}

func validateHashSet(values []string, expected map[string]struct{}, decision string) error {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		hash := strings.ToLower(value)
		if !validSHA256(hash) {
			return fmt.Errorf("reviewed cleanup plan has invalid %s hash", decision)
		}
		if _, ok := expected[hash]; !ok {
			return fmt.Errorf("reviewed cleanup plan has a hash not classified %s", decision)
		}
		if _, duplicate := seen[hash]; duplicate {
			return fmt.Errorf("reviewed cleanup plan repeats %s hash", decision)
		}
		seen[hash] = struct{}{}
	}
	if len(seen) != len(expected) {
		return fmt.Errorf("reviewed cleanup plan has %d %s hashes, expected %d", len(seen), decision, len(expected))
	}
	return nil
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func resolveCleanupArchive(root, archivePath string) (string, error) {
	absolute, err := filepath.Abs(archivePath)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, absolute)
	if err != nil || filepath.IsAbs(relative) || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("archive path is outside the reviewed Manga root")
	}
	return resolveReviewedArchivePath(root, relative)
}

func fileSHA256ForCatalog(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func confirmedAdCatalogFingerprint(ads []model.AdImageSignature) string {
	type fingerprintRow struct {
		SHA256         string `json:"sha256"`
		ByteSize       int64  `json:"byteSize"`
		PerceptualAlgo string `json:"perceptualAlgorithm"`
		PerceptualHash string `json:"perceptualHash"`
		CopyPath       string `json:"copyPath"`
	}
	rows := make([]fingerprintRow, 0, len(ads))
	for _, ad := range ads {
		rows = append(rows, fingerprintRow{ad.SHA256, ad.ByteSize, ad.PerceptualAlgo, ad.PerceptualHash, ad.CopyPath})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].SHA256 < rows[j].SHA256 })
	encoded, _ := json.Marshal(rows)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func seedValidatedReviewedCleanup(ctx context.Context, databasePath, adsDir, planPath string, plan reviewedCleanupPlan, sources []reviewedCleanupSource, summary reviewedCleanupSeedSummary) (reviewedCleanupSeedSummary, error) {
	if err := ensureAdsDirectory(adsDir); err != nil {
		return reviewedCleanupSeedSummary{}, err
	}
	planAbsolute, err := filepath.Abs(planPath)
	if err != nil {
		return reviewedCleanupSeedSummary{}, err
	}
	prepared := make([]knownAdImage, 0, len(sources))
	createdCopies := 0
	for _, source := range sources {
		info, err := os.Stat(source.archivePath)
		if err != nil || info.Size() != source.archiveSize || info.ModTime().UnixNano() != source.archiveMtime {
			return reviewedCleanupSeedSummary{}, fmt.Errorf("confirmed ad archive changed before preserving its image: %s", source.archivePath)
		}
		archiveHash, err := fileSHA256ForCatalog(source.archivePath)
		if err != nil || archiveHash != source.archiveSHA {
			return reviewedCleanupSeedSummary{}, fmt.Errorf("confirmed ad archive hash changed before preserving its image: %s", source.archivePath)
		}
		archive, err := zip.OpenReader(source.archivePath)
		if err != nil {
			return reviewedCleanupSeedSummary{}, fmt.Errorf("reopen confirmed ad source archive: %w", err)
		}
		if source.match.Index >= len(archive.File) {
			_ = archive.Close()
			return reviewedCleanupSeedSummary{}, errors.New("confirmed ad source entry disappeared before preservation")
		}
		entry := archive.File[source.match.Index]
		if entry.Name != source.match.Name || entry.CRC32 != source.match.CRC32 || entry.UncompressedSize64 != uint64(source.match.Size) {
			_ = archive.Close()
			return reviewedCleanupSeedSummary{}, fmt.Errorf("confirmed ad entry metadata changed before preservation: %s", source.archivePath)
		}
		contents, err := readReviewedArchiveEntry(entry)
		closeErr := archive.Close()
		if err != nil || closeErr != nil {
			return reviewedCleanupSeedSummary{}, fmt.Errorf("reread confirmed ad source entry: %w", errors.Join(err, closeErr))
		}
		if imageSHA256(contents) != source.match.SHA256 {
			return reviewedCleanupSeedSummary{}, fmt.Errorf("confirmed ad entry changed before preservation: %s", source.match.SHA256)
		}
		signature, err := domain.ComputeImageSignature(contents)
		if err != nil {
			return reviewedCleanupSeedSummary{}, err
		}
		extension, err := imageFileExtension(signature.Format)
		if err != nil {
			return reviewedCleanupSeedSummary{}, err
		}
		copyName := "sha256-" + signature.SHA256 + extension
		copyPath := filepath.Join(adsDir, copyName)
		if _, err := os.Lstat(copyPath); errors.Is(err, os.ErrNotExist) {
			createdCopies++
		}
		if err := ensureImageCopy(copyPath, contents, signature.SHA256); err != nil {
			return reviewedCleanupSeedSummary{}, fmt.Errorf("preserve confirmed ad %s: %w", signature.SHA256, err)
		}
		signature.Classification = "confirmed-ad"
		signature.Description = "Translator or fansubber promotional image visually confirmed in the reviewed ad cleanup batch."
		signature.Source = filepath.ToSlash(source.archivePath) + "!" + source.match.Name
		signature.CopyPath = copyName
		signature.CreatedAt = time.Now().UTC()
		signature.UpdatedAt = signature.CreatedAt
		prepared = append(prepared, knownAdImage{
			SHA256: signature.SHA256, ByteSize: signature.ByteSize,
			PerceptualAlgo: signature.PerceptualAlgo, PerceptualHash: signature.PerceptualHash,
			Width: signature.Width, Height: signature.Height, Format: signature.Format,
			Classification: "confirmed-ad",
			Description:    "Translator or fansubber promotional image visually confirmed in the reviewed ad cleanup batch.",
			Source:         filepath.ToSlash(source.archivePath) + "!" + source.match.Name,
			Evidence:       fmt.Sprintf("Visually confirmed in %s at line %d; plan %s; reviewedSelectionSha256 %s", source.decision.EvidenceFile, source.decision.EvidenceLine, planAbsolute, plan.ReviewedSelectionSHA256),
			CopyPath:       copyName, RecordedAt: time.Now().UTC(),
		})
	}

	store, err := model.OpenExisting(databasePath)
	if err != nil {
		return reviewedCleanupSeedSummary{}, fmt.Errorf("open ad signature database for seeding: %w", err)
	}
	for _, known := range prepared {
		if err := store.SaveAdImageSignature(ctx, model.AdImageSignature{
			SHA256: known.SHA256, ByteSize: known.ByteSize, PerceptualAlgo: known.PerceptualAlgo,
			PerceptualHash: known.PerceptualHash, Width: known.Width, Height: known.Height, Format: known.Format,
			Classification: known.Classification, Description: known.Description, Source: known.Source, CopyPath: known.CopyPath,
		}); err != nil {
			_ = store.Close()
			return reviewedCleanupSeedSummary{}, fmt.Errorf("save confirmed ad signature %s: %w", known.SHA256, err)
		}
	}
	manifestPath := filepath.Join(adsDir, "restore-manifest.json")
	err = store.WithAdImageRestoreManifestLock(ctx, func() error {
		manifest, err := readRestoreManifest(manifestPath)
		if err != nil {
			return fmt.Errorf("read existing ad restore manifest: %w", err)
		}
		if manifest.KnownAds == nil {
			manifest.KnownAds = []knownAdImage{}
		}
		if manifest.RemovedPages == nil {
			manifest.RemovedPages = []model.AdImageRemovedPage{}
		}
		knownIndexes := make(map[string]int, len(manifest.KnownAds))
		for i, old := range manifest.KnownAds {
			if _, exists := knownIndexes[strings.ToLower(old.SHA256)]; !exists {
				knownIndexes[strings.ToLower(old.SHA256)] = i
			}
		}
		for _, known := range prepared {
			if index, exists := knownIndexes[known.SHA256]; exists {
				if manifest.KnownAds[index].RecordedAt.IsZero() {
					manifest.KnownAds[index].RecordedAt = known.RecordedAt
				}
				manifest.KnownAds[index].ByteSize = known.ByteSize
				manifest.KnownAds[index].PerceptualAlgo = known.PerceptualAlgo
				manifest.KnownAds[index].PerceptualHash = known.PerceptualHash
				manifest.KnownAds[index].Width = known.Width
				manifest.KnownAds[index].Height = known.Height
				manifest.KnownAds[index].Format = known.Format
				manifest.KnownAds[index].Classification = known.Classification
				manifest.KnownAds[index].Description = known.Description
				manifest.KnownAds[index].Source = known.Source
				manifest.KnownAds[index].Evidence = known.Evidence
				manifest.KnownAds[index].CopyPath = known.CopyPath
				continue
			}
			knownIndexes[known.SHA256] = len(manifest.KnownAds)
			manifest.KnownAds = append(manifest.KnownAds, known)
		}
		manifest.UpdatedAt = time.Now().UTC()
		return writeRestoreManifest(manifestPath, manifest)
	})
	closeErr := store.Close()
	if err != nil {
		return reviewedCleanupSeedSummary{}, fmt.Errorf("append confirmed ad copies to restore manifest: %w", err)
	}
	if closeErr != nil {
		return reviewedCleanupSeedSummary{}, fmt.Errorf("close seeded ad signature database: %w", closeErr)
	}
	summary.CopiesCreated = createdCopies
	return summary, nil
}
