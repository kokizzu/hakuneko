package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
	"github.com/kokizzu/hakuneko-modern/presentation"
)

const cleanupPlanVersion = 1
const blockedNoPagesReason = "all pages are confirmed advertisements; preserve archive because cleanup would leave no readable pages"

type inventoryPlanDocument struct {
	Version                  int                 `json:"version"`
	Root                     string              `json:"root"`
	Complete                 bool                `json:"complete"`
	ConfirmedAdCatalogSHA256 string              `json:"confirmedAdCatalogSha256"`
	ExactConfirmedMatches    []inventoryMatchDoc `json:"exactConfirmedMatches"`
}

type inventoryMatchDoc struct {
	ArchivePath        string `json:"archivePath"`
	ArchiveSize        int64  `json:"archiveSize"`
	ArchiveModTimeNS   int64  `json:"archiveModTimeNs"`
	EntryIndex         int    `json:"entryIndex"`
	EntryName          string `json:"entryName"`
	EntryCRC32         uint32 `json:"entryCrc32"`
	EntrySize          int64  `json:"entrySize"`
	SHA256             string `json:"sha256"`
	Format             string `json:"format,omitempty"`
	ConfirmedAdSHA256  string `json:"confirmedAdSha256"`
	ConfirmedAdCopy    string `json:"confirmedAdCopy"`
	ConfirmedAdSummary string `json:"confirmedAdSummary"`
}

type cleanupPlan struct {
	Version                  int                  `json:"version"`
	Root                     string               `json:"root"`
	InventoryPath            string               `json:"inventoryPath"`
	InventorySHA256          string               `json:"inventorySha256"`
	ConfirmedAdCatalogSHA256 string               `json:"confirmedAdCatalogSha256"`
	GeneratedAt              time.Time            `json:"generatedAt"`
	ReviewedAt               time.Time            `json:"reviewedAt,omitempty"`
	ReviewedSelectionSHA256  string               `json:"reviewedSelectionSha256,omitempty"`
	CompletedAt              time.Time            `json:"completedAt,omitempty"`
	Items                    []archivePlanItem    `json:"items"`
	BlockedItems             []blockedArchiveItem `json:"blockedItems,omitempty"`
}

type blockedArchiveItem struct {
	ArchivePath      string             `json:"archivePath"`
	ArchiveSHA256    string             `json:"archiveSha256"`
	ArchiveBytes     int64              `json:"archiveBytes"`
	ArchiveModTimeNS int64              `json:"archiveModTimeNs"`
	BeforePageCount  int                `json:"beforePageCount"`
	Reason           string             `json:"reason"`
	DatabaseRefs     []chapterReference `json:"databaseRefs,omitempty"`
	Matches          []removalEntry     `json:"matches"`
}

type restoreManifestDocument struct {
	FormatVersion int                         `json:"formatVersion"`
	KnownAds      []model.AdImageRestoreKnown `json:"knownAds"`
	RemovedPages  []model.AdImageRemovedPage  `json:"removedPages"`
}

type adFingerprintRow struct {
	SHA256         string `json:"sha256"`
	ByteSize       int64  `json:"byteSize"`
	PerceptualAlgo string `json:"perceptualAlgorithm"`
	PerceptualHash string `json:"perceptualHash"`
	CopyPath       string `json:"copyPath"`
}

func main() {
	mode := flag.String("mode", "", "plan, review, apply, verify, or restore")
	databasePath := flag.String("database", "", "existing HakuNeko library SQLite database")
	root := flag.String("root", "", "mounted manga archive root")
	inventoryPath := flag.String("inventory", "", "completed inventory plan JSON")
	planPath := flag.String("plan", "", "durable ad-removal plan JSON")
	archive := flag.String("archive", "", "archive path to restore from the ad restore manifest")
	restoreAll := flag.Bool("all", false, "restore every currently unrestored archive in the manifest")
	reviewEvidenceDir := flag.String("review-evidence-dir", "", "directory containing dated visual-review-batch-*-YYYYMMDD.md files")
	expectedConfirmed := flag.Int("expected-confirmed", 252, "required number of confirmed candidate hashes for reviewed-variant planning")
	expectedAmbiguous := flag.Int("expected-ambiguous", 3, "required number of ambiguous candidate hashes for reviewed-variant planning")
	flag.Parse()

	if strings.TrimSpace(*mode) == "" || strings.TrimSpace(*databasePath) == "" || strings.TrimSpace(*root) == "" {
		fatal("--mode, --database, and --root are required")
	}
	if (*mode == "plan" || *mode == "review" || *mode == "apply" || *mode == "reviewed-variants-plan") && (strings.TrimSpace(*inventoryPath) == "" || strings.TrimSpace(*planPath) == "") {
		fatal("--inventory and --plan are required for plan, review, apply, and reviewed-variants-plan")
	}
	if *mode == "reviewed-variants-plan" && (strings.TrimSpace(*reviewEvidenceDir) == "" || *expectedConfirmed < 1 || *expectedAmbiguous < 0) {
		fatal("--review-evidence-dir and valid expected candidate counts are required for reviewed-variants-plan")
	}
	if *mode == "verify" && strings.TrimSpace(*planPath) == "" {
		fatal("--plan is required for verify")
	}
	ctx := context.Background()
	store, err := model.OpenExisting(*databasePath)
	if err != nil {
		fatal("open existing library database without migrations: %v", err)
	}
	defer store.Close()

	switch *mode {
	case "plan":
		plan, err := createCleanupPlan(ctx, store, *root, *inventoryPath)
		if err != nil {
			fatal("create ad-removal plan: %v", err)
		}
		if err := writeCleanupPlan(*planPath, plan); err != nil {
			fatal("write ad-removal plan: %v", err)
		}
		fmt.Printf("planned %d exact confirmed ad entries in %d archives; preserved %d ad-only archives (%d ad pages); %d linked chapter rows; no archive changed\n", countPlanEntries(plan), len(plan.Items), len(plan.BlockedItems), countBlockedEntries(plan), countChapterRefs(plan))
	case "reviewed-variants-plan":
		plan, err := createReviewedVariantsRemovalPlan(ctx, store, *root, *inventoryPath, *reviewEvidenceDir, *expectedConfirmed, *expectedAmbiguous)
		if err != nil {
			fatal("create reviewed-variant removal plan: %v", err)
		}
		if err := writeReviewedVariantsRemovalPlan(*planPath, plan); err != nil {
			fatal("write reviewed-variant removal plan: %v", err)
		}
		fmt.Printf("planned %d visually confirmed variant entries in %d archives; excluded %d ambiguous hashes; preserved %d ad-only archives (%d ad pages); %d linked chapter rows; no archive changed; catalog and _ads copies unchanged\n", plan.Summary.SelectedOccurrences, len(plan.Items), plan.Summary.AmbiguousExcluded, len(plan.BlockedItems), countBlockedReviewedVariantEntries(plan), countReviewedVariantChapterRefs(plan))
	case "review":
		plan, err := readCleanupPlan(*planPath)
		if err != nil {
			fatal("read ad-removal plan: %v", err)
		}
		if err := reviewCleanupPlan(ctx, store, *root, *inventoryPath, &plan); err != nil {
			fatal("review ad-removal plan: %v", err)
		}
		plan.ReviewedSelectionSHA256, err = cleanupSelectionFingerprint(plan)
		if err != nil {
			fatal("fingerprint reviewed ad-removal selection: %v", err)
		}
		plan.ReviewedAt = time.Now().UTC()
		if err := writeCleanupPlan(*planPath, plan); err != nil {
			fatal("save reviewed ad-removal plan: %v", err)
		}
		fmt.Printf("reviewed %d exact ad entries in %d archives; preserved %d ad-only archives (%d ad pages); %d linked chapter rows; no archive changed\n", countPlanEntries(plan), len(plan.Items), len(plan.BlockedItems), countBlockedEntries(plan), countChapterRefs(plan))
	case "apply":
		plan, err := readCleanupPlan(*planPath)
		if err != nil {
			fatal("read ad-removal plan: %v", err)
		}
		if err := applyCleanupPlan(ctx, store, *databasePath, *root, *inventoryPath, *planPath, &plan); err != nil {
			fatal("apply ad-removal plan: %v", err)
		}
		fmt.Printf("applied ad-page cleanup to %d archives; removed %d exact ad entries; preserved %d ad-only archives (%d ad pages); retained chapter rows updated=%d\n", countAppliedArchives(plan), countPlanEntries(plan), len(plan.BlockedItems), countBlockedEntries(plan), countChapterRefs(plan))
	case "verify":
		summary, err := verifyCleanupResults(ctx, store, *root, *planPath)
		if err != nil {
			fatal("verify ad-page cleanup: %v", err)
		}
		fmt.Printf("verified %d cleaned archives, %d preserved restore images, %d downloaded chapter rows, and %d unchanged ad-only archives (%d ad pages); reading state was not inspected or changed\n", summary.Archives, summary.RestoreImages, summary.ChapterRows, summary.BlockedArchives, summary.BlockedEntries)
	case "restore":
		if err := restoreRemovedAds(ctx, store, *databasePath, *root, *archive, *restoreAll); err != nil {
			fatal("restore ad pages: %v", err)
		}
	default:
		fatal("unsupported mode %q", *mode)
	}
}

func createCleanupPlan(ctx context.Context, store *model.Store, root, inventoryPath string) (cleanupPlan, error) {
	rootPath, err := canonicalDirectory(root)
	if err != nil {
		return cleanupPlan{}, fmt.Errorf("resolve download root: %w", err)
	}
	inventoryBytes, err := os.ReadFile(inventoryPath)
	if err != nil {
		return cleanupPlan{}, fmt.Errorf("read inventory plan: %w", err)
	}
	var inventory inventoryPlanDocument
	if err := json.Unmarshal(inventoryBytes, &inventory); err != nil {
		return cleanupPlan{}, fmt.Errorf("decode inventory plan: %w", err)
	}
	if inventory.Version != 1 || !inventory.Complete {
		return cleanupPlan{}, errors.New("ad-removal requires a completed inventory plan version 1")
	}
	inventoryRoot, err := canonicalDirectory(inventory.Root)
	if err != nil || inventoryRoot != rootPath {
		return cleanupPlan{}, errors.New("inventory root does not match the requested download root")
	}
	ads, fingerprint, err := loadConfirmedAds(ctx, store, rootPath)
	if err != nil {
		return cleanupPlan{}, err
	}
	if fingerprint != inventory.ConfirmedAdCatalogSHA256 {
		return cleanupPlan{}, errors.New("confirmed-ad catalog changed since inventory scan; rescan before planning removals")
	}
	if len(inventory.ExactConfirmedMatches) == 0 {
		return cleanupPlan{}, errors.New("completed inventory contains no exact confirmed ad matches")
	}
	adsByHash := make(map[string]model.AdImageSignature, len(ads))
	for _, ad := range ads {
		adsByHash[ad.SHA256] = ad
	}
	chapterRefs, err := chapterReferencesByArchive(ctx, store, rootPath)
	if err != nil {
		return cleanupPlan{}, fmt.Errorf("map archive records to database rows: %w", err)
	}
	itemsByPath := make(map[string]*archivePlanItem)
	for index, occurrence := range inventory.ExactConfirmedMatches {
		ad, found := adsByHash[strings.ToLower(occurrence.ConfirmedAdSHA256)]
		if !found || occurrence.ConfirmedAdCopy != ad.CopyPath || occurrence.SHA256 != ad.SHA256 {
			return cleanupPlan{}, fmt.Errorf("inventory match %d does not map to the current confirmed-ad catalog", index+1)
		}
		archivePath, info, err := safeArchivePath(rootPath, occurrence.ArchivePath)
		if err != nil {
			return cleanupPlan{}, fmt.Errorf("inventory match %d archive: %w", index+1, err)
		}
		if occurrence.ArchiveSize != info.Size() || occurrence.ArchiveModTimeNS != info.ModTime().UnixNano() {
			return cleanupPlan{}, fmt.Errorf("inventory match %d archive changed since scan: %s", index+1, archivePath)
		}
		item := itemsByPath[archivePath]
		if item == nil {
			archiveHash, err := fileSHA256(archivePath)
			if err != nil {
				return cleanupPlan{}, fmt.Errorf("hash %s: %w", archivePath, err)
			}
			beforePages, err := domain.CountCBZPages(archivePath)
			if err != nil {
				return cleanupPlan{}, fmt.Errorf("count pages in %s: %w", archivePath, err)
			}
			item = &archivePlanItem{
				ArchivePath: archivePath, ArchiveSHA256: archiveHash, ArchiveBytes: info.Size(), ArchiveModTimeNS: info.ModTime().UnixNano(),
				BeforePageCount: beforePages, State: "pending", DatabaseRefs: chapterRefs[archivePath], Matches: []removalEntry{},
			}
			itemsByPath[archivePath] = item
		}
		item.Matches = append(item.Matches, removalEntry{
			Index: occurrence.EntryIndex, Name: occurrence.EntryName, CRC32: occurrence.EntryCRC32,
			Size: occurrence.EntrySize, SHA256: occurrence.SHA256, CopyPath: ad.CopyPath,
		})
	}
	items := make([]archivePlanItem, 0, len(itemsByPath))
	blocked := make([]blockedArchiveItem, 0)
	for archivePath, item := range itemsByPath {
		if err := populateArchiveEntryMetadata(rootPath, item); err != nil {
			return cleanupPlan{}, fmt.Errorf("validate exact ad matches in %s: %w", archivePath, err)
		}
		if item.BeforePageCount-len(item.Matches) < 1 {
			blocked = append(blocked, blockedArchiveItem{
				ArchivePath: item.ArchivePath, ArchiveSHA256: item.ArchiveSHA256,
				ArchiveBytes: item.ArchiveBytes, ArchiveModTimeNS: item.ArchiveModTimeNS,
				BeforePageCount: item.BeforePageCount, Reason: blockedNoPagesReason,
				Matches: append([]removalEntry(nil), item.Matches...),
			})
			continue
		}
		item.AfterPageCount = item.BeforePageCount - len(item.Matches)
		items = append(items, *item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ArchivePath < items[j].ArchivePath })
	sort.Slice(blocked, func(i, j int) bool { return blocked[i].ArchivePath < blocked[j].ArchivePath })
	if err := validateExistingUnrestoredRemovalRecords(rootPath, items); err != nil {
		return cleanupPlan{}, err
	}
	absoluteInventory, err := filepath.Abs(inventoryPath)
	if err != nil {
		return cleanupPlan{}, err
	}
	return cleanupPlan{
		Version: cleanupPlanVersion, Root: rootPath, InventoryPath: absoluteInventory,
		InventorySHA256: bytesSHA256(inventoryBytes), ConfirmedAdCatalogSHA256: fingerprint,
		GeneratedAt: time.Now().UTC(), Items: items, BlockedItems: blocked,
	}, nil
}

func reviewCleanupPlan(ctx context.Context, store *model.Store, root, inventoryPath string, plan *cleanupPlan) error {
	if plan == nil || plan.Version != cleanupPlanVersion || (len(plan.Items) == 0 && len(plan.BlockedItems) == 0) {
		return errors.New("cleanup plan has an unsupported version or no archive items")
	}
	rootPath, err := canonicalDirectory(root)
	if err != nil || rootPath != plan.Root {
		return errors.New("requested download root does not match the cleanup plan")
	}
	inventoryBytes, err := os.ReadFile(inventoryPath)
	if err != nil {
		return fmt.Errorf("read inventory plan: %w", err)
	}
	if bytesSHA256(inventoryBytes) != plan.InventorySHA256 {
		return errors.New("inventory plan changed after cleanup planning")
	}
	var inventory inventoryPlanDocument
	if err := json.Unmarshal(inventoryBytes, &inventory); err != nil {
		return fmt.Errorf("decode inventory plan: %w", err)
	}
	if err := validateCleanupPlanSelection(inventory, *plan); err != nil {
		return fmt.Errorf("cleanup selection differs from the complete inventory: %w", err)
	}
	ads, fingerprint, err := loadConfirmedAds(ctx, store, rootPath)
	if err != nil {
		return err
	}
	if fingerprint != plan.ConfirmedAdCatalogSHA256 {
		return errors.New("confirmed-ad catalog changed after cleanup planning")
	}
	if err := validateExistingUnrestoredRemovalRecords(rootPath, plan.Items); err != nil {
		return err
	}
	adsByHash := make(map[string]model.AdImageSignature, len(ads))
	for _, ad := range ads {
		adsByHash[ad.SHA256] = ad
	}
	for index := range plan.Items {
		item := &plan.Items[index]
		if item.State != "pending" || item.AfterArchiveSHA256 != "" {
			return fmt.Errorf("item %d is no longer a fresh pending plan", index+1)
		}
		if err := validateArchivePlanItem(rootPath, *item, adsByHash); err != nil {
			return fmt.Errorf("item %d %s: %w", index+1, item.ArchivePath, err)
		}
	}
	for index, item := range plan.BlockedItems {
		if err := validateBlockedArchive(rootPath, item, adsByHash); err != nil {
			return fmt.Errorf("blocked archive %d %s: %w", index+1, item.ArchivePath, err)
		}
	}
	return nil
}

func applyCleanupPlan(ctx context.Context, store *model.Store, databasePath, root, inventoryPath, planPath string, plan *cleanupPlan) error {
	if plan == nil || plan.Version != cleanupPlanVersion || plan.ReviewedAt.IsZero() {
		return errors.New("apply requires a reviewed cleanup plan")
	}
	rootPath, err := canonicalDirectory(root)
	if err != nil || rootPath != plan.Root {
		return errors.New("requested download root does not match the reviewed plan")
	}
	inventoryBytes, err := os.ReadFile(inventoryPath)
	if err != nil {
		return fmt.Errorf("read inventory plan: %w", err)
	}
	if bytesSHA256(inventoryBytes) != plan.InventorySHA256 {
		return errors.New("inventory plan changed after review")
	}
	var inventory inventoryPlanDocument
	if err := json.Unmarshal(inventoryBytes, &inventory); err != nil {
		return fmt.Errorf("decode inventory plan: %w", err)
	}
	if err := validateCleanupPlanSelection(inventory, *plan); err != nil {
		return fmt.Errorf("cleanup selection differs from the complete inventory: %w", err)
	}
	selectionSHA256, err := cleanupSelectionFingerprint(*plan)
	if err != nil {
		return fmt.Errorf("fingerprint reviewed cleanup selection: %w", err)
	}
	if plan.ReviewedSelectionSHA256 == "" || selectionSHA256 != plan.ReviewedSelectionSHA256 {
		return errors.New("cleanup selection changed after review; review the plan again before applying")
	}
	ads, fingerprint, err := loadConfirmedAds(ctx, store, rootPath)
	if err != nil {
		return err
	}
	if fingerprint != plan.ConfirmedAdCatalogSHA256 {
		return errors.New("confirmed-ad catalog changed after review")
	}
	progress, err := openCleanupProgress(planPath+".progress.sqlite", *plan)
	if err != nil {
		return fmt.Errorf("open durable cleanup progress: %w", err)
	}
	defer progress.close()
	if err := progress.loadPlan(plan); err != nil {
		return fmt.Errorf("resume durable cleanup progress: %w", err)
	}
	adsByHash := make(map[string]model.AdImageSignature, len(ads))
	for _, ad := range ads {
		adsByHash[ad.SHA256] = ad
	}
	for index, item := range plan.BlockedItems {
		if err := validateBlockedArchive(rootPath, item, adsByHash); err != nil {
			return fmt.Errorf("blocked archive %d %s changed after review: %w", index+1, item.ArchivePath, err)
		}
	}
	for index := range plan.Items {
		item := &plan.Items[index]
		if item.State == "applied" {
			continue
		}
		relative, _ := filepath.Rel(rootPath, item.ArchivePath)
		started := time.Now()
		fmt.Printf("applying ad cleanup %d/%d: %s (%d to %d pages)\n", index+1, len(plan.Items), filepath.ToSlash(relative), item.BeforePageCount, item.AfterPageCount)
		if err := applyCleanupArchive(ctx, store, databasePath, rootPath, item, adsByHash, progress); err != nil {
			return fmt.Errorf("archive %d/%d %s: %w", index+1, len(plan.Items), item.ArchivePath, err)
		}
		fmt.Printf("applied ad cleanup %d/%d: %s in %s\n", index+1, len(plan.Items), filepath.ToSlash(relative), time.Since(started).Round(time.Second))
	}
	plan.CompletedAt = time.Now().UTC()
	// Per-archive progress is checkpointed in SQLite; serialize the large plan
	// once at completion instead of rewriting it after every archive.
	return writeCleanupPlan(planPath, *plan)
}

func applyCleanupArchive(ctx context.Context, store *model.Store, databasePath, root string, item *archivePlanItem, adsByHash map[string]model.AdImageSignature, progress *cleanupProgress) error {
	if err := validateArchivePlanItem(root, *item, adsByHash); err != nil {
		currentHash, hashErr := fileSHA256(item.ArchivePath)
		if hashErr == nil && item.AfterArchiveSHA256 != "" && currentHash == item.AfterArchiveSHA256 {
			return finishAppliedArchive(ctx, store, databasePath, item, progress)
		}
		return err
	}
	currentHash, err := fileSHA256(item.ArchivePath)
	if err != nil {
		return err
	}
	if item.AfterArchiveSHA256 != "" && currentHash == item.AfterArchiveSHA256 {
		return finishAppliedArchive(ctx, store, databasePath, item, progress)
	}
	if currentHash != item.ArchiveSHA256 {
		return errors.New("archive hash no longer matches the reviewed plan")
	}
	result, err := stagedOrRewriteArchive(root, item)
	if err != nil {
		return err
	}
	item.AfterArchiveSHA256 = result.ArchiveSHA256
	item.AfterArchiveBytes = result.ArchiveBytes
	item.StagedPath = result.TempPath
	item.State = "staged"
	if err := progress.put(*item); err != nil {
		return fmt.Errorf("checkpoint staged archive in durable progress database: %w", err)
	}
	priorRecords, err := pendingPriorRemovalRecords(root, *item)
	if err != nil {
		return fmt.Errorf("validate earlier ad removals: %w", err)
	}
	records, err := removalRecords(root, *item, result, priorRecords)
	if err != nil {
		return err
	}
	if err := domain.AppendAdImageRestoreRecords(ctx, store, root, item.ArchivePath, result.ArchiveSHA256, records); err != nil {
		return fmt.Errorf("write hash-bound restore manifest: %w", err)
	}
	currentHash, err = fileSHA256(item.ArchivePath)
	if err != nil || currentHash != item.ArchiveSHA256 {
		return errors.New("source archive changed immediately before atomic replacement")
	}
	if err := os.Rename(result.TempPath, item.ArchivePath); err != nil {
		return fmt.Errorf("atomically replace archive: %w", err)
	}
	item.StagedPath = ""
	return finishAppliedArchive(ctx, store, databasePath, item, progress)
}

func finishAppliedArchive(ctx context.Context, store *model.Store, databasePath string, item *archivePlanItem, progress *cleanupProgress) error {
	currentHash, err := fileSHA256(item.ArchivePath)
	if err != nil {
		return err
	}
	if item.AfterArchiveSHA256 == "" || currentHash != item.AfterArchiveSHA256 {
		return errors.New("archive does not match the staged post-cleanup hash")
	}
	pageCount, err := domain.CountCBZPages(item.ArchivePath)
	if err != nil || pageCount != item.AfterPageCount {
		return fmt.Errorf("post-cleanup page count verification failed: got %d, expected %d (%v)", pageCount, item.AfterPageCount, err)
	}
	info, err := os.Stat(item.ArchivePath)
	if err != nil || info.Size() != item.AfterArchiveBytes {
		return fmt.Errorf("post-cleanup size verification failed: %v", err)
	}
	if len(item.DatabaseRefs) > 0 {
		updates := make([]model.DownloadedChapterArchiveStats, 0, len(item.DatabaseRefs))
		for _, ref := range item.DatabaseRefs {
			updates = append(updates, model.DownloadedChapterArchiveStats{
				Connector: ref.Connector, MangaID: ref.MangaID, TitleKey: ref.TitleKey,
				Path: ref.Path, PageCount: pageCount, FileSizeBytes: info.Size(),
			})
		}
		updateErr := store.UpdateDownloadedChapterArchiveStats(ctx, updates)
		if updateErr != nil && !errors.Is(updateErr, sql.ErrNoRows) {
			return fmt.Errorf("update downloaded chapter page counts and sizes: %w", updateErr)
		}
		if errors.Is(updateErr, sql.ErrNoRows) {
			item.DatabaseUpdateNote = "database row disappeared after review; no reading state was changed"
		} else {
			for _, ref := range item.DatabaseRefs {
				if err := presentation.InvalidateMangaCoverCache(databasePath, ref.Connector, ref.MangaID); err != nil {
					return fmt.Errorf("invalidate cached manga cover %s/%s: %w", ref.Connector, ref.MangaID, err)
				}
			}
		}
	}
	item.State = "applied"
	item.StagedPath = ""
	return progress.put(*item)
}

type cleanupVerificationSummary struct {
	Archives        int
	RestoreImages   int
	ChapterRows     int
	BlockedArchives int
	BlockedEntries  int
}

func verifyCleanupResults(ctx context.Context, store *model.Store, root, planPath string) (cleanupVerificationSummary, error) {
	var summary cleanupVerificationSummary
	rootPath, err := canonicalDirectory(root)
	if err != nil {
		return summary, fmt.Errorf("resolve download root: %w", err)
	}
	plan, err := readCleanupPlan(planPath)
	if err != nil {
		return summary, fmt.Errorf("read cleanup plan: %w", err)
	}
	planRoot, err := canonicalDirectory(plan.Root)
	if err != nil || planRoot != rootPath {
		return summary, errors.New("cleanup plan root does not match the requested download root")
	}
	if plan.CompletedAt.IsZero() || (len(plan.Items) == 0 && len(plan.BlockedItems) == 0) {
		return summary, errors.New("cleanup plan is incomplete or empty")
	}
	ads, _, err := loadConfirmedAds(ctx, store, rootPath)
	if err != nil {
		return summary, fmt.Errorf("load confirmed ad signatures for verification: %w", err)
	}
	adsByHash := make(map[string]model.AdImageSignature, len(ads))
	for _, ad := range ads {
		adsByHash[ad.SHA256] = ad
	}

	manifestPath := filepath.Join(rootPath, "_ads", "restore-manifest.json")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return summary, fmt.Errorf("read restore manifest: %w", err)
	}
	var manifest model.AdImageRestoreManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return summary, fmt.Errorf("decode restore manifest: %w", err)
	}
	if manifest.FormatVersion != 1 {
		return summary, fmt.Errorf("unsupported restore manifest version %d", manifest.FormatVersion)
	}
	recordsByArchive := make(map[string][]model.AdImageRemovedPage)
	for _, record := range manifest.RemovedPages {
		recordsByArchive[filepath.ToSlash(filepath.Clean(filepath.FromSlash(record.ArchivePath)))] = append(recordsByArchive[filepath.ToSlash(filepath.Clean(filepath.FromSlash(record.ArchivePath)))], record)
	}

	downloadedFiles, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		return summary, fmt.Errorf("read downloaded chapter archive metadata: %w", err)
	}
	downloadedByArchive := make(map[string]model.DownloadedChapterFile, len(downloadedFiles))
	for _, downloaded := range downloadedFiles {
		downloadedByArchive[downloadedChapterArchiveKey(downloaded.Connector, downloaded.MangaID, downloaded.TitleKey, downloaded.Path)] = downloaded
	}

	for itemIndex, item := range plan.Items {
		if item.State != "applied" {
			return summary, fmt.Errorf("archive %d/%d is %q, not applied", itemIndex+1, len(plan.Items), item.State)
		}
		if err := verifyAppliedArchive(rootPath, item); err != nil {
			return summary, fmt.Errorf("archive %d/%d %s: %w", itemIndex+1, len(plan.Items), item.ArchivePath, err)
		}
		relative, err := filepath.Rel(rootPath, item.ArchivePath)
		if err != nil {
			return summary, fmt.Errorf("resolve archive relative path: %w", err)
		}
		relative = filepath.ToSlash(relative)
		archiveRecords := recordsByArchive[relative]
		priorRecords := make([]model.AdImageRemovedPage, 0, len(archiveRecords))
		for _, record := range archiveRecords {
			if record.RestoredAt.IsZero() && record.ArchiveSHA256 != item.ArchiveSHA256 {
				if record.ArchiveAfterSHA256 != item.AfterArchiveSHA256 {
					return summary, fmt.Errorf("earlier restore record for %s does not describe the final cleaned archive", relative)
				}
				priorRecords = append(priorRecords, record)
			}
		}
		matchedRecords := make(map[int]bool, len(item.Matches))
		for _, match := range item.Matches {
			originalIndex, err := originalEntryIndexAfterPriorAdRemovals(match.Index, priorRecords)
			if err != nil {
				return summary, fmt.Errorf("map restore position for %s entry %d: %w", relative, match.Index, err)
			}
			recordMatches := 0
			for _, record := range archiveRecords {
				if record.ArchiveSHA256 != item.ArchiveSHA256 || record.EntryIndex != originalIndex || record.EntryName != match.Name || record.ImageSHA256 != match.SHA256 {
					continue
				}
				if record.ArchiveAfterSHA256 != item.AfterArchiveSHA256 || !record.RestoredAt.IsZero() {
					return summary, fmt.Errorf("restore record for %s entry %d does not describe the cleaned archive", relative, match.Index)
				}
				if err := verifyRestoreImage(rootPath, record); err != nil {
					return summary, fmt.Errorf("preserved image for %s entry %d: %w", relative, match.Index, err)
				}
				recordMatches++
			}
			if recordMatches != 1 || matchedRecords[match.Index] {
				return summary, fmt.Errorf("expected one unique restore record for %s entry %d; found %d", relative, match.Index, recordMatches)
			}
			matchedRecords[match.Index] = true
			summary.RestoreImages++
		}
		if len(matchedRecords) != len(item.Matches) {
			return summary, fmt.Errorf("restore manifest entries do not match the reviewed entries for %s", relative)
		}

		if item.DatabaseUpdateNote == "" {
			for _, reference := range item.DatabaseRefs {
				key := downloadedChapterArchiveKey(reference.Connector, reference.MangaID, reference.TitleKey, reference.Path)
				downloaded, found := downloadedByArchive[key]
				if !found {
					return summary, fmt.Errorf("downloaded chapter row is missing for %s", reference.Path)
				}
				if downloaded.PageCount != item.AfterPageCount || downloaded.FileSizeBytes != item.AfterArchiveBytes {
					return summary, fmt.Errorf("downloaded chapter stats for %s are %d pages/%d bytes; want %d pages/%d bytes", reference.Path, downloaded.PageCount, downloaded.FileSizeBytes, item.AfterPageCount, item.AfterArchiveBytes)
				}
				summary.ChapterRows++
			}
		}
		summary.Archives++
	}
	for itemIndex, item := range plan.BlockedItems {
		if err := validateBlockedArchive(rootPath, item, adsByHash); err != nil {
			return summary, fmt.Errorf("blocked archive %d/%d %s: %w", itemIndex+1, len(plan.BlockedItems), item.ArchivePath, err)
		}
		summary.BlockedArchives++
		summary.BlockedEntries += len(item.Matches)
	}
	if summary.RestoreImages != countPlanEntries(plan) {
		return summary, fmt.Errorf("verified %d of %d preserved ad images", summary.RestoreImages, countPlanEntries(plan))
	}
	return summary, nil
}

func verifyAppliedArchive(root string, item archivePlanItem) error {
	if item.AfterArchiveSHA256 == "" || item.AfterArchiveBytes <= 0 || item.AfterPageCount < 1 || len(item.Matches) == 0 {
		return errors.New("applied archive verification metadata is incomplete")
	}
	archivePath, info, err := safeArchivePath(root, item.ArchivePath)
	if err != nil {
		return fmt.Errorf("resolve cleaned archive: %w", err)
	}
	if info.Size() != item.AfterArchiveBytes {
		return fmt.Errorf("archive size is %d bytes; want %d", info.Size(), item.AfterArchiveBytes)
	}
	hash, err := fileSHA256(archivePath)
	if err != nil {
		return fmt.Errorf("hash cleaned archive: %w", err)
	}
	if hash != item.AfterArchiveSHA256 {
		return errors.New("archive bytes differ from the verified post-cleanup hash")
	}
	pages, err := domain.CountCBZPages(archivePath)
	if err != nil {
		return fmt.Errorf("count cleaned archive pages: %w", err)
	}
	if pages != item.AfterPageCount {
		return fmt.Errorf("archive has %d pages; want %d", pages, item.AfterPageCount)
	}
	opened, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open cleaned archive: %w", err)
	}
	if err := opened.Close(); err != nil {
		return fmt.Errorf("close cleaned archive: %w", err)
	}
	for _, match := range item.Matches {
		copyPath, err := safeAdCopyPath(root, match.CopyPath)
		if err != nil {
			return fmt.Errorf("resolve preserved ad copy: %w", err)
		}
		copyInfo, err := os.Lstat(copyPath)
		if err != nil {
			return fmt.Errorf("inspect preserved ad copy: %w", err)
		}
		if !copyInfo.Mode().IsRegular() || copyInfo.Size() != match.Size {
			return errors.New("preserved ad copy has unexpected file type or size")
		}
		copyHash, err := fileSHA256(copyPath)
		if err != nil {
			return fmt.Errorf("hash preserved ad copy: %w", err)
		}
		if copyHash != match.SHA256 {
			return errors.New("preserved ad copy differs from the reviewed image hash")
		}
	}
	return nil
}

type cleanupMatchIdentity struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	CRC32    uint32 `json:"crc32"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	CopyPath string `json:"copyPath"`
}

type cleanupArchiveSelection struct {
	ArchivePath      string             `json:"archivePath"`
	ArchiveSHA256    string             `json:"archiveSha256"`
	ArchiveBytes     int64              `json:"archiveBytes"`
	ArchiveModTimeNS int64              `json:"archiveModTimeNs"`
	BeforePageCount  int                `json:"beforePageCount"`
	AfterPageCount   int                `json:"afterPageCount"`
	BlockedReason    string             `json:"blockedReason,omitempty"`
	DatabaseRefs     []chapterReference `json:"databaseRefs,omitempty"`
	Matches          []removalEntry     `json:"matches"`
}

type cleanupArchiveIdentity struct {
	ArchiveBytes     int64
	ArchiveModTimeNS int64
}

func validateCleanupPlanSelection(inventory inventoryPlanDocument, plan cleanupPlan) error {
	if inventory.Version != 1 || !inventory.Complete {
		return errors.New("inventory is not a completed version 1 plan")
	}
	if filepath.Clean(inventory.Root) != filepath.Clean(plan.Root) {
		return errors.New("inventory root does not match cleanup plan root")
	}

	expectedArchives := make(map[string]cleanupArchiveIdentity)
	expectedMatches := make(map[string]cleanupMatchIdentity)
	for index, occurrence := range inventory.ExactConfirmedMatches {
		relative, err := cleanArchiveRelativePath(occurrence.ArchivePath)
		if err != nil {
			return fmt.Errorf("inventory match %d has an invalid archive path: %w", index+1, err)
		}
		identity := cleanupArchiveIdentity{ArchiveBytes: occurrence.ArchiveSize, ArchiveModTimeNS: occurrence.ArchiveModTimeNS}
		if previous, found := expectedArchives[relative]; found && previous != identity {
			return fmt.Errorf("inventory archive identity is inconsistent for %s", relative)
		}
		expectedArchives[relative] = identity
		key := fmt.Sprintf("%s\x00%d", relative, occurrence.EntryIndex)
		if _, found := expectedMatches[key]; found {
			return fmt.Errorf("inventory repeats entry %d in %s", occurrence.EntryIndex, relative)
		}
		expectedMatches[key] = cleanupMatchIdentity{
			Index: occurrence.EntryIndex, Name: occurrence.EntryName, CRC32: occurrence.EntryCRC32,
			Size: occurrence.EntrySize, SHA256: occurrence.SHA256, CopyPath: occurrence.ConfirmedAdCopy,
		}
	}

	selectedArchives := make(map[string]cleanupArchiveIdentity)
	selectedMatches := make(map[string]cleanupMatchIdentity)
	addArchive := func(relative string, identity cleanupArchiveIdentity, matches []removalEntry) error {
		if previous, found := selectedArchives[relative]; found {
			return fmt.Errorf("cleanup plan repeats archive %s (previous identity %+v)", relative, previous)
		}
		selectedArchives[relative] = identity
		for _, match := range matches {
			key := fmt.Sprintf("%s\x00%d", relative, match.Index)
			if _, found := selectedMatches[key]; found {
				return fmt.Errorf("cleanup plan repeats entry %d in %s", match.Index, relative)
			}
			selectedMatches[key] = cleanupMatchIdentity{
				Index: match.Index, Name: match.Name, CRC32: match.CRC32,
				Size: match.Size, SHA256: match.SHA256, CopyPath: match.CopyPath,
			}
		}
		return nil
	}
	for index, item := range plan.Items {
		relative, err := cleanupPlanRelativePath(plan.Root, item.ArchivePath)
		if err != nil {
			return fmt.Errorf("cleanup item %d has an invalid archive path: %w", index+1, err)
		}
		if err := addArchive(relative, cleanupArchiveIdentity{ArchiveBytes: item.ArchiveBytes, ArchiveModTimeNS: item.ArchiveModTimeNS}, item.Matches); err != nil {
			return err
		}
	}
	for index, item := range plan.BlockedItems {
		relative, err := cleanupPlanRelativePath(plan.Root, item.ArchivePath)
		if err != nil {
			return fmt.Errorf("blocked item %d has an invalid archive path: %w", index+1, err)
		}
		if err := addArchive(relative, cleanupArchiveIdentity{ArchiveBytes: item.ArchiveBytes, ArchiveModTimeNS: item.ArchiveModTimeNS}, item.Matches); err != nil {
			return err
		}
	}
	if len(selectedArchives) != len(expectedArchives) {
		return fmt.Errorf("cleanup plan contains %d archives, inventory contains %d exact-match archives", len(selectedArchives), len(expectedArchives))
	}
	for relative, expected := range expectedArchives {
		selected, found := selectedArchives[relative]
		if !found || selected != expected {
			return fmt.Errorf("cleanup archive identity is missing or changed for %s", relative)
		}
	}
	if len(selectedMatches) != len(expectedMatches) {
		return fmt.Errorf("cleanup plan contains %d exact entries, inventory contains %d", len(selectedMatches), len(expectedMatches))
	}
	for key, expected := range expectedMatches {
		selected, found := selectedMatches[key]
		if !found || selected != expected {
			return fmt.Errorf("cleanup entry is missing or changed for %s entry %d", strings.SplitN(key, "\x00", 2)[0], expected.Index)
		}
	}
	return nil
}

func cleanupPlanRelativePath(root, archivePath string) (string, error) {
	relative, err := filepath.Rel(root, archivePath)
	if err != nil || filepath.IsAbs(relative) || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("archive path is outside the cleanup root")
	}
	return cleanArchiveRelativePath(relative)
}

func cleanArchiveRelativePath(archivePath string) (string, error) {
	if filepath.IsAbs(archivePath) {
		return "", errors.New("absolute archive path is not allowed")
	}
	cleaned := filepath.Clean(filepath.FromSlash(archivePath))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", errors.New("archive path escapes the root")
	}
	return filepath.ToSlash(cleaned), nil
}

func cleanupSelectionFingerprint(plan cleanupPlan) (string, error) {
	selection := make([]cleanupArchiveSelection, 0, len(plan.Items)+len(plan.BlockedItems))
	for _, item := range plan.Items {
		matches := append([]removalEntry(nil), item.Matches...)
		sort.Slice(matches, func(i, j int) bool { return matches[i].Index < matches[j].Index })
		databaseRefs := append([]chapterReference(nil), item.DatabaseRefs...)
		sort.Slice(databaseRefs, func(i, j int) bool {
			left, right := databaseRefs[i], databaseRefs[j]
			if left.Connector != right.Connector {
				return left.Connector < right.Connector
			}
			if left.MangaID != right.MangaID {
				return left.MangaID < right.MangaID
			}
			if left.TitleKey != right.TitleKey {
				return left.TitleKey < right.TitleKey
			}
			return left.Path < right.Path
		})
		selection = append(selection, cleanupArchiveSelection{
			ArchivePath: item.ArchivePath, ArchiveSHA256: item.ArchiveSHA256, ArchiveBytes: item.ArchiveBytes,
			ArchiveModTimeNS: item.ArchiveModTimeNS, BeforePageCount: item.BeforePageCount, AfterPageCount: item.AfterPageCount,
			DatabaseRefs: databaseRefs, Matches: matches,
		})
	}
	for _, item := range plan.BlockedItems {
		matches := append([]removalEntry(nil), item.Matches...)
		sort.Slice(matches, func(i, j int) bool { return matches[i].Index < matches[j].Index })
		selection = append(selection, cleanupArchiveSelection{
			ArchivePath: item.ArchivePath, ArchiveSHA256: item.ArchiveSHA256, ArchiveBytes: item.ArchiveBytes,
			ArchiveModTimeNS: item.ArchiveModTimeNS, BeforePageCount: item.BeforePageCount,
			BlockedReason: item.Reason, Matches: matches,
		})
	}
	sort.Slice(selection, func(i, j int) bool { return selection[i].ArchivePath < selection[j].ArchivePath })
	serialized, err := json.Marshal(struct {
		Root      string                    `json:"root"`
		Selection []cleanupArchiveSelection `json:"selection"`
	}{Root: plan.Root, Selection: selection})
	if err != nil {
		return "", err
	}
	return bytesSHA256(serialized), nil
}

func downloadedChapterArchiveKey(connector, mangaID, titleKey, path string) string {
	return strings.Join([]string{connector, mangaID, titleKey, path}, "\x00")
}

func stagedOrRewriteArchive(root string, item *archivePlanItem) (archiveRewriteResult, error) {
	if item.StagedPath != "" {
		stagedPath := filepath.Clean(item.StagedPath)
		if filepath.Dir(stagedPath) != filepath.Dir(item.ArchivePath) || !strings.HasPrefix(filepath.Base(stagedPath), ".hakuneko-ad-cleanup-") || !strings.HasSuffix(stagedPath, ".tmp") {
			return archiveRewriteResult{}, errors.New("checkpointed staged path is outside the archive directory or has an unexpected name")
		}
		info, err := os.Lstat(stagedPath)
		if err == nil {
			if !info.Mode().IsRegular() || item.AfterArchiveSHA256 == "" || info.Size() != item.AfterArchiveBytes {
				return archiveRewriteResult{}, errors.New("checkpointed staged archive is not a verified regular file")
			}
			hash, err := fileSHA256(stagedPath)
			if err != nil || hash != item.AfterArchiveSHA256 {
				return archiveRewriteResult{}, errors.New("checkpointed staged archive hash changed")
			}
			pages, err := domain.CountCBZPages(stagedPath)
			if err != nil || pages != item.AfterPageCount {
				return archiveRewriteResult{}, errors.New("checkpointed staged archive page count changed")
			}
			stageInfo, _ := os.Stat(stagedPath)
			return archiveRewriteResult{TempPath: stagedPath, ArchiveSHA256: hash, ArchiveBytes: stageInfo.Size(), PageCount: pages, RemovedCount: len(item.Matches), RemovedEntries: item.Matches}, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return archiveRewriteResult{}, fmt.Errorf("inspect checkpointed staged archive: %w", err)
		}
	}
	result, err := rewriteArchiveWithoutAds(root, *item)
	if err != nil {
		return result, err
	}
	if item.AfterArchiveSHA256 != "" && result.ArchiveSHA256 != item.AfterArchiveSHA256 {
		_ = os.Remove(result.TempPath)
		return archiveRewriteResult{}, errors.New("re-created staged archive differs from the checkpointed post-cleanup hash")
	}
	return result, nil
}

func validateArchivePlanItem(root string, item archivePlanItem, adsByHash map[string]model.AdImageSignature) error {
	archivePath, info, err := safeArchivePath(root, item.ArchivePath)
	if err != nil {
		return err
	}
	if archivePath != item.ArchivePath {
		return errors.New("archive path is not canonical")
	}
	hash, err := fileSHA256(archivePath)
	if err != nil {
		return err
	}
	if hash != item.ArchiveSHA256 {
		return errors.New("archive hash differs from the reviewed source hash")
	}
	if (item.ArchiveBytes > 0 && info.Size() != item.ArchiveBytes) || (item.ArchiveModTimeNS != 0 && info.ModTime().UnixNano() != item.ArchiveModTimeNS) {
		return errors.New("archive size or modification time differs from the reviewed plan")
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer archive.Close()
	seen := make(map[int]struct{}, len(item.Matches))
	for _, match := range item.Matches {
		if _, duplicate := seen[match.Index]; duplicate {
			return fmt.Errorf("entry index %d is duplicated", match.Index)
		}
		seen[match.Index] = struct{}{}
		if match.Index < 0 || match.Index >= len(archive.File) {
			return fmt.Errorf("entry index %d is outside archive", match.Index)
		}
		entry := archive.File[match.Index]
		if entry.Name != match.Name || entry.CRC32 != match.CRC32 || int64(entry.UncompressedSize64) != match.Size {
			return fmt.Errorf("entry %d metadata differs from the reviewed plan", match.Index)
		}
		ad, ok := adsByHash[match.SHA256]
		if !ok || ad.CopyPath != match.CopyPath || ad.ByteSize != match.Size {
			return fmt.Errorf("entry %d does not map to a current confirmed-ad signature", match.Index)
		}
		if err := verifyPlannedAdEntry(root, entry, match); err != nil {
			return fmt.Errorf("entry %d: %w", match.Index, err)
		}
	}
	pages, err := domain.CountCBZPages(archivePath)
	if err != nil {
		return fmt.Errorf("count archive pages: %w", err)
	}
	if pages != item.BeforePageCount || pages-len(item.Matches) != item.AfterPageCount || item.AfterPageCount < 1 {
		return fmt.Errorf("page count changed or removal would leave no pages: before=%d current=%d removed=%d after=%d", item.BeforePageCount, pages, len(item.Matches), item.AfterPageCount)
	}
	return nil
}

func validateBlockedArchive(root string, item blockedArchiveItem, adsByHash map[string]model.AdImageSignature) error {
	if item.Reason != blockedNoPagesReason || item.BeforePageCount < 1 || len(item.Matches) != item.BeforePageCount {
		return errors.New("blocked item does not describe an archive containing only confirmed ad pages")
	}
	archivePath, info, err := safeArchivePath(root, item.ArchivePath)
	if err != nil {
		return err
	}
	if archivePath != item.ArchivePath || info.Size() != item.ArchiveBytes || info.ModTime().UnixNano() != item.ArchiveModTimeNS {
		return errors.New("blocked archive path, size, or modification time changed after planning")
	}
	hash, err := fileSHA256(archivePath)
	if err != nil {
		return fmt.Errorf("hash blocked archive: %w", err)
	}
	if hash != item.ArchiveSHA256 {
		return errors.New("blocked archive hash changed after planning")
	}
	pages, err := domain.CountCBZPages(archivePath)
	if err != nil {
		return fmt.Errorf("count blocked archive pages: %w", err)
	}
	if pages != item.BeforePageCount || pages-len(item.Matches) >= 1 {
		return fmt.Errorf("blocked archive now has %d pages and %d confirmed ad entries; it no longer matches the all-ad-only review", pages, len(item.Matches))
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open blocked archive: %w", err)
	}
	defer archive.Close()
	seen := make(map[int]struct{}, len(item.Matches))
	for _, match := range item.Matches {
		if match.Index < 0 || match.Index >= len(archive.File) {
			return fmt.Errorf("blocked ad entry index %d is outside the archive", match.Index)
		}
		if _, duplicate := seen[match.Index]; duplicate {
			return fmt.Errorf("blocked ad entry index %d is duplicated", match.Index)
		}
		seen[match.Index] = struct{}{}
		entry := archive.File[match.Index]
		if entry.Name != match.Name || entry.CRC32 != match.CRC32 || int64(entry.UncompressedSize64) != match.Size {
			return fmt.Errorf("blocked ad entry %d metadata changed after planning", match.Index)
		}
		ad, ok := adsByHash[match.SHA256]
		if !ok || ad.CopyPath != match.CopyPath || ad.ByteSize != match.Size {
			return fmt.Errorf("blocked ad entry %d does not map to a current confirmed-ad signature", match.Index)
		}
		if err := verifyPlannedAdEntry(root, entry, match); err != nil {
			return fmt.Errorf("verify blocked ad entry %d: %w", match.Index, err)
		}
	}
	return nil
}

func populateArchiveEntryMetadata(root string, item *archivePlanItem) error {
	archive, err := zip.OpenReader(item.ArchivePath)
	if err != nil {
		return err
	}
	defer archive.Close()
	seen := make(map[int]struct{}, len(item.Matches))
	for index := range item.Matches {
		match := &item.Matches[index]
		if _, duplicate := seen[match.Index]; duplicate || match.Index < 0 || match.Index >= len(archive.File) {
			return fmt.Errorf("invalid or duplicate entry index %d", match.Index)
		}
		seen[match.Index] = struct{}{}
		entry := archive.File[match.Index]
		if entry.Name != match.Name || entry.CRC32 != match.CRC32 || int64(entry.UncompressedSize64) != match.Size {
			return fmt.Errorf("entry %d metadata differs from inventory", match.Index)
		}
		if err := verifyPlannedAdEntry(root, entry, *match); err != nil {
			return err
		}
		match.Metadata = metadataFromZipHeader(entry.FileHeader)
	}
	return nil
}

func metadataFromZipHeader(header zip.FileHeader) entryMetadata {
	modifiedUnix := int64(0)
	if !header.Modified.IsZero() {
		modifiedUnix = header.Modified.Unix()
	}
	return entryMetadata{
		Method: header.Method, ModifiedUnix: modifiedUnix, ModifiedDate: header.ModifiedDate, ModifiedTime: header.ModifiedTime,
		Comment: header.Comment, Extra: append([]byte(nil), header.Extra...), NonUTF8: header.NonUTF8,
		CreatorVersion: header.CreatorVersion, ReaderVersion: header.ReaderVersion, Flags: header.Flags, ExternalAttrs: header.ExternalAttrs,
	}
}

func removalRecords(root string, item archivePlanItem, result archiveRewriteResult, priorRecords []model.AdImageRemovedPage) ([]model.AdImageRemovedPage, error) {
	relative, _ := filepath.Rel(root, item.ArchivePath)
	records := make([]model.AdImageRemovedPage, 0, len(result.RemovedEntries))
	for _, entry := range result.RemovedEntries {
		originalIndex, err := originalEntryIndexAfterPriorAdRemovals(entry.Index, priorRecords)
		if err != nil {
			return nil, fmt.Errorf("map restore position for %s entry %d: %w", relative, entry.Index, err)
		}
		modified := time.Time{}
		if entry.Metadata.ModifiedUnix != 0 {
			modified = time.Unix(entry.Metadata.ModifiedUnix, 0).UTC()
		}
		records = append(records, model.AdImageRemovedPage{
			ArchivePath: filepath.ToSlash(relative), ArchiveSHA256: item.ArchiveSHA256, ArchiveAfterSHA256: result.ArchiveSHA256,
			EntryName: entry.Name, EntryIndex: originalIndex, EntryCRC32: entry.CRC32,
			EntryMetadata: model.AdImageEntryMetadata{
				Method: entry.Metadata.Method, Modified: modified,
				ModifiedDate: entry.Metadata.ModifiedDate, ModifiedTime: entry.Metadata.ModifiedTime,
				Comment: entry.Metadata.Comment, Extra: entry.Metadata.Extra, NonUTF8: entry.Metadata.NonUTF8,
				CreatorVersion: entry.Metadata.CreatorVersion, ReaderVersion: entry.Metadata.ReaderVersion,
				Flags: entry.Metadata.Flags, ExternalAttrs: entry.Metadata.ExternalAttrs,
			},
			ImageSHA256: entry.SHA256, CopyPath: entry.CopyPath, RemovedAt: time.Now().UTC(),
		})
	}
	return records, nil
}

func loadConfirmedAds(ctx context.Context, store *model.Store, root string) ([]model.AdImageSignature, string, error) {
	ads, err := store.ListAdImageSignatures(ctx, "confirmed-ad")
	if err != nil {
		return nil, "", err
	}
	for _, ad := range ads {
		if filepath.Base(ad.CopyPath) != ad.CopyPath || ad.CopyPath == "." || ad.CopyPath == "" {
			return nil, "", fmt.Errorf("confirmed ad %s has an unsafe copy path", ad.SHA256)
		}
		copyPath, err := safeAdCopyPath(root, ad.CopyPath)
		if err != nil {
			return nil, "", fmt.Errorf("confirmed ad %s: %w", ad.SHA256, err)
		}
		info, err := os.Lstat(copyPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() != ad.ByteSize {
			return nil, "", fmt.Errorf("confirmed ad %s copy is unavailable or has the wrong size: %v", ad.SHA256, err)
		}
		hash, err := fileSHA256(copyPath)
		if err != nil || hash != ad.SHA256 {
			return nil, "", fmt.Errorf("confirmed ad %s preserved copy hash mismatch: %v", ad.SHA256, err)
		}
	}
	return ads, adCatalogFingerprint(ads), nil
}

func adCatalogFingerprint(ads []model.AdImageSignature) string {
	rows := make([]adFingerprintRow, 0, len(ads))
	for _, ad := range ads {
		rows = append(rows, adFingerprintRow{SHA256: ad.SHA256, ByteSize: ad.ByteSize, PerceptualAlgo: ad.PerceptualAlgo, PerceptualHash: ad.PerceptualHash, CopyPath: ad.CopyPath})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].SHA256 < rows[j].SHA256 })
	encoded, _ := json.Marshal(rows)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func chapterReferencesByArchive(ctx context.Context, store *model.Store, root string) (map[string][]chapterReference, error) {
	files, err := store.ListDownloadedChapterFiles(ctx)
	if err != nil {
		return nil, err
	}
	result := make(map[string][]chapterReference)
	seen := make(map[string]struct{})
	for _, file := range files {
		path := file.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		path = filepath.Clean(path)
		key := path + "\x00" + file.Connector + "\x00" + file.MangaID + "\x00" + file.TitleKey
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		result[path] = append(result[path], chapterReference{Connector: file.Connector, MangaID: file.MangaID, TitleKey: file.TitleKey, Path: file.Path})
	}
	return result, nil
}

func validateExistingUnrestoredRemovalRecords(root string, items []archivePlanItem) error {
	manifestPath := filepath.Join(root, "_ads", "restore-manifest.json")
	info, err := os.Lstat(manifestPath)
	if err != nil {
		return fmt.Errorf("inspect ad restore manifest: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("ad restore manifest is not a regular file")
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	var manifest restoreManifestDocument
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("decode ad restore manifest: %w", err)
	}
	if manifest.FormatVersion != 1 {
		return fmt.Errorf("unsupported restore manifest version %d", manifest.FormatVersion)
	}
	byArchive := make(map[string][]model.AdImageRemovedPage, len(items))
	for _, record := range manifest.RemovedPages {
		key := filepath.ToSlash(filepath.Clean(filepath.FromSlash(record.ArchivePath)))
		byArchive[key] = append(byArchive[key], record)
	}
	for _, item := range items {
		relative, err := filepath.Rel(root, item.ArchivePath)
		if err != nil {
			return err
		}
		if err := validatePriorRemovalRecordsForItem(root, item, byArchive[filepath.ToSlash(relative)]); err != nil {
			return fmt.Errorf("validate existing restore records for %s: %w", filepath.ToSlash(relative), err)
		}
	}
	return nil
}

func pendingPriorRemovalRecords(root string, item archivePlanItem) ([]model.AdImageRemovedPage, error) {
	manifestPath := filepath.Join(root, "_ads", "restore-manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read ad restore manifest: %w", err)
	}
	var manifest restoreManifestDocument
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("decode ad restore manifest: %w", err)
	}
	if manifest.FormatVersion != 1 {
		return nil, fmt.Errorf("unsupported restore manifest version %d", manifest.FormatVersion)
	}
	relative, err := filepath.Rel(root, item.ArchivePath)
	if err != nil {
		return nil, err
	}
	key := filepath.ToSlash(filepath.Clean(filepath.FromSlash(relative)))
	all := make([]model.AdImageRemovedPage, 0)
	for _, record := range manifest.RemovedPages {
		if filepath.ToSlash(filepath.Clean(filepath.FromSlash(record.ArchivePath))) == key && record.RestoredAt.IsZero() {
			all = append(all, record)
		}
	}
	prior := make([]model.AdImageRemovedPage, 0, len(all))
	for _, record := range all {
		if record.ArchiveSHA256 == item.ArchiveSHA256 {
			if item.AfterArchiveSHA256 == "" || record.ArchiveAfterSHA256 != item.AfterArchiveSHA256 {
				return nil, errors.New("restore manifest already contains a conflicting record for this cleanup plan")
			}
			if record.RestorePendingArchiveSHA256 != "" || record.RestorePendingPath != "" {
				return nil, errors.New("a restore is already in progress for this archive")
			}
			if err := verifyRestoreImage(root, record); err != nil {
				return nil, fmt.Errorf("verify checkpointed removed image at entry %d: %w", record.EntryIndex, err)
			}
			continue
		}
		if record.ArchiveAfterSHA256 != item.ArchiveSHA256 && (item.AfterArchiveSHA256 == "" || record.ArchiveAfterSHA256 != item.AfterArchiveSHA256) {
			return nil, errors.New("an earlier removal record does not match the current cleanup archive")
		}
		if record.RestorePendingArchiveSHA256 != "" || record.RestorePendingPath != "" {
			return nil, errors.New("an earlier removal is in the middle of a restore")
		}
		if err := verifyRestoreImage(root, record); err != nil {
			return nil, fmt.Errorf("verify earlier removed image at entry %d: %w", record.EntryIndex, err)
		}
		prior = append(prior, record)
	}
	if err := validateRestorePositions(item.ArchivePath, all, len(prior)); err != nil {
		return nil, err
	}
	sort.Slice(prior, func(i, j int) bool { return prior[i].EntryIndex < prior[j].EntryIndex })
	return prior, nil
}

func validatePriorRemovalRecordsForItem(root string, item archivePlanItem, records []model.AdImageRemovedPage) error {
	if len(records) == 0 {
		return nil
	}
	archiveHash, err := fileSHA256(item.ArchivePath)
	if err != nil {
		return err
	}
	if archiveHash != item.ArchiveSHA256 {
		return errors.New("archive hash differs from the cleanup plan")
	}
	pending := make([]model.AdImageRemovedPage, 0, len(records))
	for _, record := range records {
		if !record.RestoredAt.IsZero() {
			continue
		}
		if record.ArchiveSHA256 == item.ArchiveSHA256 || record.ArchiveAfterSHA256 != item.ArchiveSHA256 {
			return errors.New("pending restore record does not match the current archive state")
		}
		if record.RestorePendingArchiveSHA256 != "" || record.RestorePendingPath != "" {
			return errors.New("a restore is already in progress for this archive")
		}
		if err := verifyRestoreImage(root, record); err != nil {
			return fmt.Errorf("verify preserved page: %w", err)
		}
		pending = append(pending, record)
	}
	return validateRestorePositions(item.ArchivePath, pending, len(pending))
}

func validateRestorePositions(archivePath string, records []model.AdImageRemovedPage, priorRemovedCount int) error {
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer archive.Close()
	positions := make(map[int]struct{}, len(records))
	maxPosition := len(archive.File) + priorRemovedCount
	for _, record := range records {
		if !record.RestoredAt.IsZero() {
			continue
		}
		if record.EntryIndex < 0 || record.EntryIndex >= maxPosition {
			return fmt.Errorf("restore entry position %d is outside the archive", record.EntryIndex)
		}
		if _, duplicate := positions[record.EntryIndex]; duplicate {
			return fmt.Errorf("duplicate restore entry position %d", record.EntryIndex)
		}
		positions[record.EntryIndex] = struct{}{}
	}
	return nil
}

func originalEntryIndexAfterPriorAdRemovals(currentIndex int, prior []model.AdImageRemovedPage) (int, error) {
	if currentIndex < 0 {
		return 0, errors.New("current entry index is negative")
	}
	positions := make([]int, 0, len(prior))
	seen := make(map[int]struct{}, len(prior))
	for _, record := range prior {
		if record.EntryIndex < 0 {
			return 0, errors.New("prior restore entry index is negative")
		}
		if _, duplicate := seen[record.EntryIndex]; duplicate {
			return 0, fmt.Errorf("duplicate prior restore entry index %d", record.EntryIndex)
		}
		seen[record.EntryIndex] = struct{}{}
		positions = append(positions, record.EntryIndex)
	}
	sort.Ints(positions)
	originalIndex := currentIndex
	for _, position := range positions {
		if position > originalIndex {
			break
		}
		originalIndex++
	}
	return originalIndex, nil
}

func safeArchivePath(root, path string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", nil, err
	}
	if filepath.Clean(resolved) != filepath.Clean(absPath) {
		return "", nil, errors.New("archive path traverses a symbolic link")
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", nil, errors.New("archive path is outside the manga download root")
	}
	info, err := os.Lstat(resolved)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errors.New("archive is not a regular file")
	}
	return resolved, info, nil
}

func canonicalDirectory(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("directory path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func readCleanupPlan(path string) (cleanupPlan, error) {
	var plan cleanupPlan
	data, err := os.ReadFile(path)
	if err != nil {
		return plan, err
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		return plan, err
	}
	if plan.Version != cleanupPlanVersion {
		return plan, fmt.Errorf("unsupported cleanup plan version %d", plan.Version)
	}
	return plan, nil
}

func writeCleanupPlan(path string, plan cleanupPlan) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary, err := os.CreateTemp(filepath.Dir(path), ".manga-ad-removal-plan-*.tmp")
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
	return os.Rename(temporaryPath, path)
}

func countPlanEntries(plan cleanupPlan) int {
	count := 0
	for _, item := range plan.Items {
		count += len(item.Matches)
	}
	return count
}

func countBlockedEntries(plan cleanupPlan) int {
	count := 0
	for _, item := range plan.BlockedItems {
		count += len(item.Matches)
	}
	return count
}

func countChapterRefs(plan cleanupPlan) int {
	count := 0
	for _, item := range plan.Items {
		count += len(item.DatabaseRefs)
	}
	return count
}

func countAppliedArchives(plan cleanupPlan) int {
	count := 0
	for _, item := range plan.Items {
		if item.State == "applied" {
			count++
		}
	}
	return count
}

func bytesSHA256(contents []byte) string {
	sum := sha256.Sum256(contents)
	return hex.EncodeToString(sum[:])
}

func fatal(format string, values ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", values...)
	os.Exit(1)
}
