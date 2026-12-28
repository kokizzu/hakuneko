package main

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

var visualReviewHashCell = regexp.MustCompile("^`?([0-9a-fA-F]{64})`?$")

const reviewedVariantInventoryPlanVersion = 1

type reviewedVariantInventory struct {
	Version                  int                 `json:"version"`
	Root                     string              `json:"root"`
	Complete                 bool                `json:"complete"`
	GeneratedAt              time.Time           `json:"generatedAt"`
	ConfirmedAdCatalogSHA256 string              `json:"confirmedAdCatalogSha256"`
	ExactConfirmedMatches    []inventoryMatchDoc `json:"exactConfirmedMatches"`
	NearConfirmedCandidates  []inventoryMatchDoc `json:"nearConfirmedCandidates"`
	ArchiveErrors            []json.RawMessage   `json:"archiveErrors"`
}

type reviewedVariantEvidenceFile struct {
	Path          string `json:"path"`
	SHA256        string `json:"sha256"`
	CandidateRows int    `json:"candidateRows"`
	ConfirmedRows int    `json:"confirmedRows"`
	AmbiguousRows int    `json:"ambiguousRows"`
	NonAdRows     int    `json:"nonAdRows"`
}

type reviewedVariantDecision struct {
	SHA256       string `json:"sha256"`
	Decision     string `json:"decision"`
	EvidenceFile string `json:"evidenceFile"`
	EvidenceLine int    `json:"evidenceLine"`
	EvidenceRow  string `json:"evidenceRow"`
	Occurrences  int    `json:"occurrences"`
}

type reviewedVariantRemovalSummary struct {
	CandidateHashes        int `json:"candidateHashes"`
	ConfirmedHashes        int `json:"confirmedHashes"`
	AmbiguousExcluded      int `json:"ambiguousExcluded"`
	NonAdExcluded          int `json:"nonAdExcluded"`
	SelectedOccurrences    int `json:"selectedOccurrences"`
	AffectedArchives       int `json:"affectedArchives"`
	BlockedAdOnlyArchives  int `json:"blockedAdOnlyArchives"`
	InventoryArchiveErrors int `json:"inventoryArchiveErrors"`
	LinkedChapterRows      int `json:"linkedChapterRows"`
	UnmatchedHashes        int `json:"unmatchedHashes"`
}

type reviewedVariantRemovalPlan struct {
	Version                  int                           `json:"version"`
	PlanType                 string                        `json:"planType"`
	GeneratedAt              time.Time                     `json:"generatedAt"`
	Root                     string                        `json:"root"`
	InventoryPath            string                        `json:"inventoryPath"`
	InventorySHA256          string                        `json:"inventorySha256"`
	InventoryGeneratedAt     time.Time                     `json:"inventoryGeneratedAt"`
	ConfirmedAdCatalogSHA256 string                        `json:"confirmedAdCatalogSha256"`
	ReviewEvidenceFiles      []reviewedVariantEvidenceFile `json:"reviewEvidenceFiles"`
	Summary                  reviewedVariantRemovalSummary `json:"summary"`
	SelectedSHA256           []string                      `json:"selectedSha256"`
	ExcludedAmbiguousSHA256  []string                      `json:"excludedAmbiguousSha256"`
	ExcludedNonAdSHA256      []string                      `json:"excludedNonAdSha256"`
	UnmatchedSHA256          []string                      `json:"unmatchedSha256"`
	CandidateReviews         []reviewedVariantDecision     `json:"candidateReviews"`
	ReviewedSelectionSHA256  string                        `json:"reviewedSelectionSha256"`
	Items                    []archivePlanItem             `json:"items"`
	BlockedItems             []blockedArchiveItem          `json:"blockedItems,omitempty"`
	ApplyReadiness           string                        `json:"applyReadiness"`
}

func createReviewedVariantsRemovalPlan(ctx context.Context, store *model.Store, root, inventoryPath, evidenceDir string, expectedConfirmed, expectedAmbiguous int) (reviewedVariantRemovalPlan, error) {
	rootPath, err := canonicalDirectory(root)
	if err != nil {
		return reviewedVariantRemovalPlan{}, fmt.Errorf("resolve Manga root: %w", err)
	}
	inventoryBytes, err := os.ReadFile(inventoryPath)
	if err != nil {
		return reviewedVariantRemovalPlan{}, fmt.Errorf("read completed inventory: %w", err)
	}
	var inventory reviewedVariantInventory
	if err := json.Unmarshal(inventoryBytes, &inventory); err != nil {
		return reviewedVariantRemovalPlan{}, fmt.Errorf("decode completed inventory: %w", err)
	}
	if inventory.Version != reviewedVariantInventoryPlanVersion || !inventory.Complete {
		return reviewedVariantRemovalPlan{}, errors.New("reviewed-variant planning requires a complete inventory plan version 1")
	}
	inventoryRoot, err := canonicalDirectory(inventory.Root)
	if err != nil || inventoryRoot != rootPath {
		return reviewedVariantRemovalPlan{}, errors.New("completed inventory root does not match the requested Manga root")
	}
	reviews, evidenceFiles, err := readVisualReviewEvidence(evidenceDir)
	if err != nil {
		return reviewedVariantRemovalPlan{}, err
	}
	confirmed, ambiguous, nonAd := 0, 0, 0
	for _, review := range reviews {
		switch review.Decision {
		case "confirmed-ad":
			confirmed++
		case "ambiguous":
			ambiguous++
		case "non-ad":
			nonAd++
		default:
			return reviewedVariantRemovalPlan{}, fmt.Errorf("unsupported visual-review decision %q", review.Decision)
		}
	}
	if err := validateVisualReviewScope(confirmed, ambiguous, nonAd, expectedConfirmed, expectedAmbiguous); err != nil {
		return reviewedVariantRemovalPlan{}, err
	}

	selected := make(map[string]int, confirmed)
	reviewed := make(map[string]string, len(reviews))
	excludedAmbiguous := make([]string, 0, ambiguous)
	excludedNonAd := make([]string, 0, nonAd)
	for index := range reviews {
		review := &reviews[index]
		reviewed[review.SHA256] = review.Decision
		if review.Decision == "confirmed-ad" {
			selected[review.SHA256] = 0
		} else if review.Decision == "ambiguous" {
			excludedAmbiguous = append(excludedAmbiguous, review.SHA256)
		} else {
			excludedNonAd = append(excludedNonAd, review.SHA256)
		}
	}
	selectedOccurrences := make(map[string]inventoryMatchDoc)
	reviewedOccurrences := make(map[string]inventoryMatchDoc)
	for _, occurrence := range inventory.ExactConfirmedMatches {
		if _, found := reviewed[strings.ToLower(occurrence.SHA256)]; found {
			if err := addReviewedVariantOccurrence(reviewedOccurrences, occurrence); err != nil {
				return reviewedVariantRemovalPlan{}, err
			}
		}
	}
	for _, occurrence := range inventory.NearConfirmedCandidates {
		if _, found := reviewed[strings.ToLower(occurrence.SHA256)]; found {
			if err := addReviewedVariantOccurrence(reviewedOccurrences, occurrence); err != nil {
				return reviewedVariantRemovalPlan{}, err
			}
		}
	}
	occurrenceCounts := make(map[string]int, len(reviews))
	for _, occurrence := range reviewedOccurrences {
		hash := strings.ToLower(occurrence.SHA256)
		occurrenceCounts[hash]++
		if reviewed[hash] == "confirmed-ad" {
			selectedOccurrences[fmt.Sprintf("%s\x00%d", filepath.ToSlash(occurrence.ArchivePath), occurrence.EntryIndex)] = occurrence
		}
	}
	for _, occurrence := range selectedOccurrences {
		selected[strings.ToLower(occurrence.SHA256)]++
	}
	unmatched := make([]string, 0)
	for hash, count := range selected {
		if count == 0 {
			unmatched = append(unmatched, hash)
		}
	}
	sort.Strings(unmatched)
	sort.Strings(excludedAmbiguous)
	sort.Strings(excludedNonAd)
	if len(unmatched) > 0 {
		return reviewedVariantRemovalPlan{}, fmt.Errorf("%d confirmed hashes have no occurrence in the complete inventory; refusing to emit a partial plan", len(unmatched))
	}

	chapterRefs, err := chapterReferencesByArchive(ctx, store, rootPath)
	if err != nil {
		return reviewedVariantRemovalPlan{}, fmt.Errorf("map archives to downloaded chapter rows: %w", err)
	}
	itemsByPath := make(map[string]*archivePlanItem)
	copyPathByHash := make(map[string]string, len(selected))
	for _, occurrence := range selectedOccurrences {
		archivePath, info, err := safeArchivePath(rootPath, occurrence.ArchivePath)
		if err != nil {
			return reviewedVariantRemovalPlan{}, fmt.Errorf("selected archive %q: %w", occurrence.ArchivePath, err)
		}
		if info.Size() != occurrence.ArchiveSize || info.ModTime().UnixNano() != occurrence.ArchiveModTimeNS {
			return reviewedVariantRemovalPlan{}, fmt.Errorf("selected archive changed since the complete inventory: %s", archivePath)
		}
		item := itemsByPath[archivePath]
		if item == nil {
			archiveHash, err := fileSHA256(archivePath)
			if err != nil {
				return reviewedVariantRemovalPlan{}, fmt.Errorf("hash selected archive %s: %w", archivePath, err)
			}
			pageCount, err := domain.CountCBZPages(archivePath)
			if err != nil {
				return reviewedVariantRemovalPlan{}, fmt.Errorf("count image pages in %s: %w", archivePath, err)
			}
			item = &archivePlanItem{
				ArchivePath: archivePath, ArchiveSHA256: archiveHash, ArchiveBytes: info.Size(),
				ArchiveModTimeNS: info.ModTime().UnixNano(), BeforePageCount: pageCount,
				State: "pending", DatabaseRefs: chapterRefs[archivePath], Matches: []removalEntry{},
			}
			itemsByPath[archivePath] = item
		}
		hash := strings.ToLower(occurrence.SHA256)
		copyPath := reviewedVariantCopyPath(hash, reviewedVariantFormat(occurrence))
		if prior := copyPathByHash[hash]; prior != "" && prior != copyPath {
			return reviewedVariantRemovalPlan{}, fmt.Errorf("same reviewed image hash %s has inconsistent formats %q and %q", hash, prior, copyPath)
		}
		copyPathByHash[hash] = copyPath
		item.Matches = append(item.Matches, removalEntry{
			Index: occurrence.EntryIndex, Name: occurrence.EntryName, CRC32: occurrence.EntryCRC32,
			Size: occurrence.EntrySize, SHA256: hash, CopyPath: copyPath,
		})
	}

	items := make([]archivePlanItem, 0, len(itemsByPath))
	blocked := make([]blockedArchiveItem, 0)
	for archivePath, item := range itemsByPath {
		sort.Slice(item.Matches, func(i, j int) bool { return item.Matches[i].Index < item.Matches[j].Index })
		archive, err := zip.OpenReader(archivePath)
		if err != nil {
			return reviewedVariantRemovalPlan{}, fmt.Errorf("open selected archive %s: %w", archivePath, err)
		}
		for index := range item.Matches {
			match := &item.Matches[index]
			if match.Index < 0 || match.Index >= len(archive.File) {
				_ = archive.Close()
				return reviewedVariantRemovalPlan{}, fmt.Errorf("selected entry index %d is outside %s", match.Index, archivePath)
			}
			entry := archive.File[match.Index]
			if entry.Name != match.Name || entry.CRC32 != match.CRC32 || int64(entry.UncompressedSize64) != match.Size {
				_ = archive.Close()
				return reviewedVariantRemovalPlan{}, fmt.Errorf("selected entry metadata changed in %s at index %d", archivePath, match.Index)
			}
			if err := verifyInventoryImageEntry(entry, *match); err != nil {
				_ = archive.Close()
				return reviewedVariantRemovalPlan{}, fmt.Errorf("verify selected entry %s[%d]: %w", archivePath, match.Index, err)
			}
			match.Metadata = metadataFromZipHeader(entry.FileHeader)
		}
		if err := archive.Close(); err != nil {
			return reviewedVariantRemovalPlan{}, fmt.Errorf("close selected archive %s: %w", archivePath, err)
		}
		if item.BeforePageCount-len(item.Matches) < 1 {
			blocked = append(blocked, blockedArchiveItem{
				ArchivePath: item.ArchivePath, ArchiveSHA256: item.ArchiveSHA256, ArchiveBytes: item.ArchiveBytes,
				ArchiveModTimeNS: item.ArchiveModTimeNS, BeforePageCount: item.BeforePageCount,
				Reason: blockedNoPagesReason, DatabaseRefs: item.DatabaseRefs, Matches: append([]removalEntry(nil), item.Matches...),
			})
			continue
		}
		item.AfterPageCount = item.BeforePageCount - len(item.Matches)
		items = append(items, *item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ArchivePath < items[j].ArchivePath })
	sort.Slice(blocked, func(i, j int) bool { return blocked[i].ArchivePath < blocked[j].ArchivePath })
	all := cleanupPlan{Root: rootPath, Items: items, BlockedItems: blocked}
	selectionFingerprint, err := cleanupSelectionFingerprint(all)
	if err != nil {
		return reviewedVariantRemovalPlan{}, fmt.Errorf("fingerprint reviewed selection: %w", err)
	}
	linkedChapterRows := countChapterRefs(all)
	for _, blockedItem := range blocked {
		linkedChapterRows += len(blockedItem.DatabaseRefs)
	}

	for index := range reviews {
		reviews[index].Occurrences = occurrenceCounts[reviews[index].SHA256]
	}
	absoluteInventory, err := filepath.Abs(inventoryPath)
	if err != nil {
		return reviewedVariantRemovalPlan{}, err
	}
	plan := reviewedVariantRemovalPlan{
		Version: 1, PlanType: "visual-review-confirmed-perceptual-ad-removal", GeneratedAt: time.Now().UTC(),
		Root: rootPath, InventoryPath: absoluteInventory, InventorySHA256: bytesSHA256(inventoryBytes),
		InventoryGeneratedAt: inventory.GeneratedAt, ConfirmedAdCatalogSHA256: inventory.ConfirmedAdCatalogSHA256,
		ReviewEvidenceFiles: evidenceFiles,
		Summary: reviewedVariantRemovalSummary{
			CandidateHashes: len(reviews), ConfirmedHashes: confirmed, AmbiguousExcluded: ambiguous, NonAdExcluded: nonAd,
			SelectedOccurrences: len(selectedOccurrences), AffectedArchives: len(items), BlockedAdOnlyArchives: len(blocked),
			InventoryArchiveErrors: len(inventory.ArchiveErrors), LinkedChapterRows: linkedChapterRows, UnmatchedHashes: len(unmatched),
		},
		SelectedSHA256: sortedSelectedHashes(reviews, "confirmed-ad"), ExcludedAmbiguousSHA256: excludedAmbiguous,
		ExcludedNonAdSHA256: excludedNonAd, UnmatchedSHA256: unmatched, CandidateReviews: reviews,
		ReviewedSelectionSHA256: selectionFingerprint, Items: items, BlockedItems: blocked,
		ApplyReadiness: "review-only evidence plan; standard cleanup apply requires preserved _ads copies, catalog seeding, and a refreshed inventory",
	}
	return plan, nil
}

func readVisualReviewEvidence(directory string) ([]reviewedVariantDecision, []reviewedVariantEvidenceFile, error) {
	paths, err := filepath.Glob(filepath.Join(directory, "visual-review-batch-*-20261228.md"))
	if err != nil {
		return nil, nil, fmt.Errorf("list visual-review batches: %w", err)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, nil, errors.New("no dated visual-review batch files found")
	}
	reviews := make([]reviewedVariantDecision, 0, 255)
	evidenceFiles := make([]reviewedVariantEvidenceFile, 0, len(paths))
	seen := make(map[string]struct{})
	for _, path := range paths {
		fileBytes, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("read visual-review batch %s: %w", path, err)
		}
		fileEvidence := reviewedVariantEvidenceFile{Path: path, SHA256: bytesSHA256(fileBytes)}
		scanner := bufio.NewScanner(strings.NewReader(string(fileBytes)))
		scanner.Buffer(make([]byte, 4096), 1<<20)
		lineNumber := 0
		for scanner.Scan() {
			lineNumber++
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "|") {
				continue
			}
			cells := strings.Split(line, "|")
			if len(cells) < 3 {
				continue
			}
			firstCell := strings.TrimSpace(cells[1])
			match := visualReviewHashCell.FindStringSubmatch(firstCell)
			if len(match) != 2 {
				continue
			}
			hash := strings.ToLower(match[1])
			if _, duplicate := seen[hash]; duplicate {
				return nil, nil, fmt.Errorf("visual-review hash %s appears more than once", hash)
			}
			seen[hash] = struct{}{}
			row := strings.Join(cells[1:len(cells)-1], " | ")
			decision := classifyVisualReviewRow(row)
			reviews = append(reviews, reviewedVariantDecision{
				SHA256: hash, Decision: decision, EvidenceFile: path, EvidenceLine: lineNumber, EvidenceRow: row,
			})
			fileEvidence.CandidateRows++
			switch decision {
			case "confirmed-ad":
				fileEvidence.ConfirmedRows++
			case "ambiguous":
				fileEvidence.AmbiguousRows++
			case "non-ad":
				fileEvidence.NonAdRows++
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, nil, fmt.Errorf("scan visual-review batch %s: %w", path, err)
		}
		evidenceFiles = append(evidenceFiles, fileEvidence)
	}
	sort.Slice(reviews, func(i, j int) bool { return reviews[i].SHA256 < reviews[j].SHA256 })
	return reviews, evidenceFiles, nil
}

func classifyVisualReviewRow(row string) string {
	lower := strings.ToLower(row)
	if strings.Contains(lower, "ambiguous") || strings.Contains(lower, "uncertain") {
		return "ambiguous"
	}
	if strings.Contains(lower, "non-ad") || strings.Contains(lower, "not an ad") || strings.Contains(lower, "false positive") {
		return "non-ad"
	}
	return "confirmed-ad"
}

func validateVisualReviewScope(confirmed, ambiguous, nonAd, expectedConfirmed, expectedAmbiguous int) error {
	if confirmed != expectedConfirmed || ambiguous != expectedAmbiguous || nonAd != 0 {
		return fmt.Errorf("visual review scope is %d confirmed, %d ambiguous, %d non-ad; expected %d confirmed, %d ambiguous, 0 non-ad", confirmed, ambiguous, nonAd, expectedConfirmed, expectedAmbiguous)
	}
	return nil
}

func addReviewedVariantOccurrence(occurrences map[string]inventoryMatchDoc, occurrence inventoryMatchDoc) error {
	key := fmt.Sprintf("%s\x00%d", filepath.ToSlash(occurrence.ArchivePath), occurrence.EntryIndex)
	if previous, found := occurrences[key]; found {
		if previous.ArchiveSize != occurrence.ArchiveSize || previous.ArchiveModTimeNS != occurrence.ArchiveModTimeNS || previous.EntryName != occurrence.EntryName || previous.EntryCRC32 != occurrence.EntryCRC32 || previous.EntrySize != occurrence.EntrySize || !strings.EqualFold(previous.SHA256, occurrence.SHA256) {
			return fmt.Errorf("inventory has conflicting identities for selected entry %s[%d]", occurrence.ArchivePath, occurrence.EntryIndex)
		}
		if previous.Format != "" && occurrence.Format != "" && !strings.EqualFold(previous.Format, occurrence.Format) {
			return fmt.Errorf("inventory has conflicting image formats for selected entry %s[%d]", occurrence.ArchivePath, occurrence.EntryIndex)
		}
		if previous.Format == "" && occurrence.Format != "" {
			previous.Format = occurrence.Format
			occurrences[key] = previous
		}
		return nil
	}
	occurrences[key] = occurrence
	return nil
}

func reviewedVariantFormat(occurrence inventoryMatchDoc) string {
	if strings.TrimSpace(occurrence.Format) != "" {
		return occurrence.Format
	}
	switch strings.ToLower(filepath.Ext(occurrence.EntryName)) {
	case ".jpg", ".jpeg":
		return "jpeg"
	case ".png":
		return "png"
	case ".webp":
		return "webp"
	case ".gif":
		return "gif"
	default:
		return ""
	}
}

func verifyInventoryImageEntry(entry *zip.File, match removalEntry) error {
	if entry == nil || match.Size < 0 || len(match.SHA256) != sha256.Size*2 {
		return errors.New("selected entry has incomplete size or SHA-256")
	}
	reader, err := entry.Open()
	if err != nil {
		return err
	}
	hash := sha256.New()
	count, readErr := io.Copy(hash, io.LimitReader(reader, match.Size+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		return errors.Join(readErr, closeErr)
	}
	if count != match.Size || hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(match.SHA256) {
		return errors.New("selected archive bytes do not match the reviewed image SHA-256 and size")
	}
	return nil
}

func reviewedVariantCopyPath(hash, format string) string {
	extension := ".bin"
	switch strings.ToLower(format) {
	case "jpeg", "jpg":
		extension = ".jpg"
	case "png":
		extension = ".png"
	case "webp":
		extension = ".webp"
	case "gif":
		extension = ".gif"
	}
	return "sha256-" + strings.ToLower(hash) + extension
}

func sortedSelectedHashes(reviews []reviewedVariantDecision, decision string) []string {
	hashes := make([]string, 0)
	for _, review := range reviews {
		if review.Decision == decision {
			hashes = append(hashes, review.SHA256)
		}
	}
	sort.Strings(hashes)
	return hashes
}

func writeReviewedVariantsRemovalPlan(path string, plan reviewedVariantRemovalPlan) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("refusing to replace existing reviewed-variant plan %s", path)
	} else if !os.IsNotExist(err) {
		return err
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary, err := os.CreateTemp(filepath.Dir(path), ".manga-ad-reviewed-variants-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = temporary.Close(); _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0o600); err != nil {
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return nil
}

func countBlockedReviewedVariantEntries(plan reviewedVariantRemovalPlan) int {
	count := 0
	for _, item := range plan.BlockedItems {
		count += len(item.Matches)
	}
	return count
}

func countReviewedVariantChapterRefs(plan reviewedVariantRemovalPlan) int {
	count := 0
	for _, item := range plan.Items {
		count += len(item.DatabaseRefs)
	}
	for _, item := range plan.BlockedItems {
		count += len(item.DatabaseRefs)
	}
	return count
}
