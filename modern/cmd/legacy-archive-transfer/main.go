package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
	_ "modernc.org/sqlite"
)

type sourceIdentity struct {
	connector string
	mangaID   string
}

type chapterRecord struct {
	id, title, language string
}

type archiveRecord struct {
	path, connector, mangaID, title, status string
	titleID, directoryName, extension       string
	sizeBytes, modifiedNS                   int64
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type transferItem struct {
	sourcePath, targetPath                         string
	connector, mangaID, chapterID, title, titleKey string
	chapterTitle, language                         string
	status, reason                                 string
	sizeBytes, modifiedNS                          int64
	pageCount                                      int
}

type planSummary struct {
	Database         string         `json:"database"`
	AuditManifest    string         `json:"auditManifest"`
	SourceRoot       string         `json:"sourceRoot"`
	TargetRoot       string         `json:"targetRoot"`
	Plan             string         `json:"plan"`
	CanonicalTitleID string         `json:"canonicalTitleId,omitempty"`
	Archives         int            `json:"archives"`
	Matched          int            `json:"matched"`
	Ready            int            `json:"readyForReview"`
	ReadyBytes       int64          `json:"readyBytes"`
	AlreadyTracked   int            `json:"alreadyTracked"`
	Excluded         int            `json:"excludedForReview"`
	NoChapter        int            `json:"noCachedChapter"`
	Ambiguous        int            `json:"ambiguousChapter"`
	StatusCounts     map[string]int `json:"statusCounts"`
	ElapsedMS        int64          `json:"elapsedMs"`
}

func main() {
	database := flag.String("database", "", "read-only HakuNeko library SQLite database")
	auditManifest := flag.String("audit-manifest", "", "read-only legacy archive audit manifest")
	targetRoot := flag.String("target-root", "", "canonical title archive root")
	plan := flag.String("plan", "", "new durable SQLite transfer plan path")
	applyPlan := flag.Bool("apply-plan", false, "apply the exact ready items recorded in an existing transfer plan")
	reportPlan := flag.Bool("report-plan", false, "read-only report of a saved transfer plan and apply failures")
	listPendingReady := flag.Bool("list-pending-ready", false, "read-only list of exact ready plan rows not yet applied")
	listPendingTracked := flag.Bool("list-pending-tracked", false, "read-only list of one mapped archive candidate per pending source")
	trackedLimit := flag.Int("tracked-limit", 25, "maximum pending tracked-source candidates to list")
	trackedOffset := flag.Int("tracked-offset", 0, "number of pending tracked-source candidates to skip before listing")
	compareConflicts := flag.Bool("compare-conflicts", false, "read-only compare image page sequences for existing-target conflicts")
	compareDuplicateTargets := flag.Bool("compare-duplicate-targets", false, "read-only compare image page sequences for legacy archives that resolve to one target")
	applyConflicts := flag.Bool("apply-reviewed-conflicts", false, "remove only identical duplicate sources listed in a reviewed conflict report")
	conflictReport := flag.String("conflict-report", "", "saved exact conflict comparison report for reviewed duplicate cleanup")
	duplicateTargetReport := flag.String("duplicate-target-report", "", "new report path for exact duplicate-target page comparisons")
	compareTracked := flag.Bool("compare-tracked-copies", false, "read-only compare legacy archives already tracked by the library")
	compareAppliedTransfers := flag.Bool("compare-applied-transfers", false, "read-only compare completed canonical transfers to their retained legacy archives")
	trackedSourcePath := flag.String("tracked-source-path", "", "compare only this exact pending tracked legacy archive path")
	applyTracked := flag.Bool("apply-reviewed-tracked-duplicates", false, "remove exact duplicate copies from a reviewed tracked-copy report")
	trackedCopyReport := flag.String("tracked-copy-report", "", "saved tracked-copy comparison report")
	compareExactArchivePair := flag.Bool("compare-exact-archive-pair", false, "read-only compare the ordered image pages of two exact archive paths")
	sourceArchivePath := flag.String("source-archive", "", "exact first archive path for a read-only page-sequence comparison")
	targetArchivePath := flag.String("target-archive", "", "exact second archive path for a read-only page-sequence comparison")
	archivePairReport := flag.String("archive-pair-report", "", "new report path for a read-only exact archive-pair comparison")
	excludeSourcePath := flag.String("exclude-source-path", "", "exact source archive to preserve for separate review while building a transfer plan")
	canonicalTitleID := flag.String("canonical-title-id", "", "include only archive rows assigned to this exact canonical title ID")
	limit := flag.Int("limit", 0, "maximum ready plan items to apply in this run; zero applies all resumable items")
	flag.Parse()

	started := time.Now()
	if *compareExactArchivePair {
		result, err := compareExactArchivePairPaths(*sourceArchivePath, *targetArchivePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if strings.TrimSpace(*archivePairReport) != "" {
			if err := writeExactArchivePairReport(*archivePairReport, result); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *applyPlan {
		result, err := applyTransferPlan(context.Background(), *database, *plan, *targetRoot, *limit)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		result.ElapsedMS = time.Since(started).Milliseconds()
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *reportPlan {
		result, err := reportTransferPlan(context.Background(), *plan)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *listPendingReady {
		result, err := listPendingReadyTransfers(context.Background(), *plan)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *listPendingTracked {
		result, err := listPendingTrackedCopies(context.Background(), *plan, *trackedLimit, *trackedOffset)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *compareConflicts {
		result, err := compareBlockedPageConflicts(context.Background(), *plan)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *compareDuplicateTargets {
		result, err := compareDuplicateTargetGroups(context.Background(), *plan)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if strings.TrimSpace(*duplicateTargetReport) != "" {
			if err := writeDuplicateTargetComparisonReport(*duplicateTargetReport, result); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *applyConflicts {
		result, err := applyReviewedConflictDuplicates(context.Background(), *plan, *conflictReport)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		result.ElapsedMS = time.Since(started).Milliseconds()
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *compareTracked || *compareAppliedTransfers {
		if *compareTracked && *compareAppliedTransfers {
			fmt.Fprintln(os.Stderr, "tracked-copy comparison scopes are mutually exclusive")
			os.Exit(2)
		}
		scope := trackedCopyScopeAlreadyTracked
		if *compareAppliedTransfers {
			scope = trackedCopyScopeAppliedTransfers
		}
		result, err := compareTrackedPageCopies(context.Background(), *plan, *trackedSourcePath, scope)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if strings.TrimSpace(*trackedCopyReport) != "" {
			if err := writeTrackedCopyReportFile(*trackedCopyReport, result); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *applyTracked {
		result, err := applyReviewedTrackedDuplicates(context.Background(), *plan, *trackedCopyReport)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		result.ElapsedMS = time.Since(started).Milliseconds()
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	result, err := buildTransferPlanFiltered(context.Background(), *database, *auditManifest, *targetRoot, *plan, *excludeSourcePath, *canonicalTitleID)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	result.ElapsedMS = time.Since(started).Milliseconds()
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func buildTransferPlan(ctx context.Context, databasePath, auditPath, targetRoot, planPath, excludeSourcePath string) (planSummary, error) {
	return buildTransferPlanFiltered(ctx, databasePath, auditPath, targetRoot, planPath, excludeSourcePath, "")
}

func buildTransferPlanFiltered(ctx context.Context, databasePath, auditPath, targetRoot, planPath, excludeSourcePath, canonicalTitleID string) (planSummary, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(auditPath) == "" || strings.TrimSpace(targetRoot) == "" || strings.TrimSpace(planPath) == "" {
		return planSummary{}, errors.New("database, audit-manifest, target-root, and plan are required")
	}
	var err error
	for label, path := range map[string]*string{"database": &databasePath, "audit manifest": &auditPath, "target root": &targetRoot, "plan": &planPath} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return planSummary{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	if databasePath == auditPath || databasePath == planPath || auditPath == planPath {
		return planSummary{}, errors.New("database, audit manifest, and plan must be different files")
	}
	targetInfo, err := os.Stat(targetRoot)
	if err != nil {
		return planSummary{}, fmt.Errorf("inspect canonical title root: %w", err)
	}
	if !targetInfo.IsDir() {
		return planSummary{}, fmt.Errorf("canonical title root %q is not a directory", targetRoot)
	}
	if pathWithinRoot(planPath, targetRoot) {
		return planSummary{}, errors.New("transfer plan must be stored outside the canonical title root")
	}
	if _, err := os.Lstat(planPath); err == nil {
		return planSummary{}, fmt.Errorf("refusing to overwrite existing transfer plan %q", planPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return planSummary{}, fmt.Errorf("inspect transfer plan path: %w", err)
	}

	db, err := openReadOnly(databasePath)
	if err != nil {
		return planSummary{}, fmt.Errorf("open library database read-only: %w", err)
	}
	defer db.Close()
	manifest, err := openReadOnly(auditPath)
	if err != nil {
		return planSummary{}, fmt.Errorf("open archive audit manifest read-only: %w", err)
	}
	defer manifest.Close()

	var auditedDatabase, sourceRoot, auditState string
	if err := manifest.QueryRowContext(ctx, `SELECT database_path,source_root,state FROM audit_meta WHERE id=1`).Scan(&auditedDatabase, &sourceRoot, &auditState); err != nil {
		return planSummary{}, fmt.Errorf("read archive audit source root: %w", err)
	}
	auditedDatabase, err = filepath.Abs(auditedDatabase)
	if err != nil {
		return planSummary{}, fmt.Errorf("resolve audited database path: %w", err)
	}
	if auditedDatabase != databasePath {
		return planSummary{}, fmt.Errorf("audit manifest references database %q, not %q", auditedDatabase, databasePath)
	}
	if auditState != "complete" {
		return planSummary{}, fmt.Errorf("archive audit manifest state is %q, not complete", auditState)
	}
	sourceRoot, err = filepath.Abs(sourceRoot)
	if err != nil {
		return planSummary{}, fmt.Errorf("resolve archive source root: %w", err)
	}
	if pathWithinRoot(planPath, sourceRoot) {
		return planSummary{}, errors.New("transfer plan must be stored outside the audited archive root")
	}
	archives, err := loadArchives(ctx, manifest)
	if err != nil {
		return planSummary{}, err
	}
	canonicalTitleID = strings.TrimSpace(canonicalTitleID)
	if canonicalTitleID != "" {
		filtered := make([]archiveRecord, 0)
		for _, archive := range archives {
			if archive.titleID == canonicalTitleID {
				filtered = append(filtered, archive)
			}
		}
		if len(filtered) == 0 {
			return planSummary{}, fmt.Errorf("canonical title ID %q is not present in the reviewed archive audit manifest", canonicalTitleID)
		}
		archives = filtered
	}
	excludedPath := ""
	if strings.TrimSpace(excludeSourcePath) != "" {
		excludedPath, err = filepath.Abs(excludeSourcePath)
		if err != nil {
			return planSummary{}, fmt.Errorf("resolve excluded source archive path: %w", err)
		}
		if !pathWithinRoot(excludedPath, sourceRoot) {
			return planSummary{}, errors.New("excluded source archive must be inside the audited archive root")
		}
		found := false
		for _, archive := range archives {
			sourcePath, ok := safeArchivePath(sourceRoot, archive.path)
			if ok && filepath.Clean(sourcePath) == filepath.Clean(excludedPath) {
				found = true
				break
			}
		}
		if !found {
			return planSummary{}, errors.New("excluded source archive is not present in the reviewed audit manifest")
		}
	}
	snapshot, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return planSummary{}, fmt.Errorf("begin read-only library snapshot: %w", err)
	}
	defer snapshot.Rollback()
	byTitle, byNumber, err := loadChapterIndex(ctx, snapshot)
	if err != nil {
		return planSummary{}, err
	}
	downloads, err := loadDownloadedIndex(ctx, snapshot)
	if err != nil {
		return planSummary{}, err
	}
	if err := snapshot.Commit(); err != nil {
		return planSummary{}, fmt.Errorf("finish read-only library snapshot: %w", err)
	}

	result := planSummary{Database: databasePath, AuditManifest: auditPath, SourceRoot: sourceRoot, TargetRoot: targetRoot, Plan: planPath, CanonicalTitleID: canonicalTitleID, Archives: len(archives), StatusCounts: make(map[string]int)}
	items := make([]transferItem, 0, len(archives))
	for _, archive := range archives {
		item := transferItem{connector: archive.connector, mangaID: archive.mangaID, title: archive.title, status: "not-matched"}
		if sourcePath, ok := safeArchivePath(sourceRoot, archive.path); ok {
			item.sourcePath = sourcePath
		} else {
			item.sourcePath = archive.path
		}
		if excludedPath != "" && filepath.Clean(item.sourcePath) == filepath.Clean(excludedPath) {
			item.status = "excluded-for-review"
			item.reason = "exact source archive was excluded from this reviewed transfer plan"
			result.Excluded++
			items = append(items, item)
			continue
		}
		if archive.status != "matched" || archive.connector == "" || archive.mangaID == "" || archive.directoryName == "" {
			item.status = "blocked-title-identity"
			item.reason = "archive audit did not resolve a canonical source and title directory"
			items = append(items, item)
			continue
		}
		result.Matched++
		label := strings.TrimSuffix(filepath.Base(archive.path), filepath.Ext(archive.path))
		identity := sourceIdentity{connector: archive.connector, mangaID: archive.mangaID}
		candidates := exactChapterCandidates(byTitle, identity, label)
		if len(candidates) == 0 {
			candidates = ordinalChapterCandidates(byNumber, identity, label)
		}
		if language := archiveLanguage(label); language != "" {
			candidates = candidatesForLanguage(candidates, language)
		}
		candidates = uniqueChapterRecords(candidates)
		if len(candidates) == 0 {
			item.status = "no-cached-chapter"
			result.NoChapter++
			items = append(items, item)
			continue
		}
		if len(candidates) != 1 {
			item.status = "ambiguous-chapter"
			result.Ambiguous++
			items = append(items, item)
			continue
		}
		chapter := candidates[0]
		item.chapterID = chapter.id
		item.chapterTitle = chapter.title
		item.language = chapter.language
		if item.language == "" && archive.connector != "mangadex" {
			item.language = "en"
		}
		item.titleKey = domain.ChapterTitleKey(chapter.title, item.language)
		if _, ok := downloads[identity][item.titleKey]; ok {
			item.status = "already-tracked"
			result.AlreadyTracked++
			items = append(items, item)
			continue
		}
		sourcePath, ok := safeArchivePath(sourceRoot, archive.path)
		if !ok {
			item.status = "blocked-source-path"
			item.reason = "manifest source path escapes the audited archive root"
			items = append(items, item)
			continue
		}
		item.sourcePath = sourcePath
		info, err := os.Lstat(sourcePath)
		if err != nil {
			item.status = "blocked-source-unavailable"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		if !info.Mode().IsRegular() || info.Size() != archive.sizeBytes || info.ModTime().UnixNano() != archive.modifiedNS {
			item.status = "blocked-stale-audit"
			item.reason = "source type, size, or modification time differs from the audit snapshot"
			items = append(items, item)
			continue
		}
		item.sizeBytes, item.modifiedNS = info.Size(), info.ModTime().UnixNano()
		extension, supported := normalizedArchiveExtension(archive.extension)
		if !supported || (extension != ".cbz" && extension != ".cbr") {
			item.status = "blocked-unsupported-format"
			item.reason = "archive extension is not CBZ/ZIP or CBR/RAR"
			items = append(items, item)
			continue
		}
		if extension == ".cbr" {
			item.status = "blocked-reader-format"
			item.reason = "CBR/RAR page verification is not supported by the current Go reader"
			items = append(items, item)
			continue
		}
		item.pageCount, err = domain.CountCBZPages(sourcePath)
		if err != nil {
			item.status = "blocked-invalid-archive"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		if item.pageCount == 0 {
			item.status = "blocked-no-pages"
			item.reason = "valid ZIP archive contains no recognized page images"
			items = append(items, item)
			continue
		}
		item.targetPath, err = canonicalArchiveTarget(targetRoot, archive.directoryName, archive.connector, archive.mangaID, item.language, chapter.title, archive.extension)
		if err != nil {
			item.status = "blocked-target-path"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		if !pathWithinRoot(item.targetPath, targetRoot) {
			item.status = "blocked-target-path"
			item.reason = "canonical target path escapes the configured download root"
			items = append(items, item)
			continue
		}
		if _, err := os.Lstat(item.targetPath); err == nil {
			item.status = "blocked-target-exists"
			item.reason = "canonical target already exists and needs hash comparison"
			items = append(items, item)
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			item.status = "blocked-target-inspection"
			item.reason = err.Error()
			items = append(items, item)
			continue
		}
		item.status = "ready"
		items = append(items, item)
	}

	duplicates := duplicateTargets(items)
	for index := range items {
		if items[index].status == "ready" && duplicates[items[index].targetPath] {
			items[index].status = "blocked-duplicate-target"
			items[index].reason = "multiple legacy archives resolve to the same canonical source/chapter path"
		}
	}
	for _, item := range items {
		result.StatusCounts[item.status]++
		if item.status == "ready" {
			result.Ready++
			result.ReadyBytes += item.sizeBytes
		}
	}
	if err := writePlan(ctx, planPath, result, items); err != nil {
		return planSummary{}, err
	}
	return result, nil
}

type transferApplySummary struct {
	Plan       string `json:"plan"`
	Database   string `json:"database"`
	TargetRoot string `json:"targetRoot"`
	Ready      int    `json:"ready"`
	Applied    int    `json:"applied"`
	Blocked    int    `json:"blocked"`
	Pending    int    `json:"pending"`
	Attempted  int    `json:"attemptedThisRun"`
	ElapsedMS  int64  `json:"elapsedMs,omitempty"`
}

type plannedApplyItem struct {
	transferItem
	applyStatus string
	applyError  string
	contentHash string
	tempPath    string
	appliedAt   int64
}

type transferApplyFailure struct {
	SourcePath string `json:"sourcePath"`
	TargetPath string `json:"targetPath"`
	Connector  string `json:"connector"`
	MangaID    string `json:"mangaId"`
	ChapterID  string `json:"chapterId"`
	Title      string `json:"title"`
	TitleKey   string `json:"titleKey"`
	Language   string `json:"language"`
	Status     string `json:"status"`
	Error      string `json:"error"`
}

type transferPlanReport struct {
	Plan              string                 `json:"plan"`
	Database          string                 `json:"database"`
	SourceRoot        string                 `json:"sourceRoot"`
	TargetRoot        string                 `json:"targetRoot"`
	Archives          int                    `json:"archives"`
	Ready             int                    `json:"ready"`
	ReadyBytes        int64                  `json:"readyBytes"`
	Applied           int                    `json:"applied"`
	Blocked           int                    `json:"blocked"`
	Failed            int                    `json:"failed"`
	Deferred          int                    `json:"deferred"`
	Pending           int                    `json:"pending"`
	PlanStatusCounts  map[string]int         `json:"planStatusCounts"`
	ApplyStatusCounts map[string]int         `json:"applyStatusCounts"`
	FailureSamples    []transferApplyFailure `json:"failureSamples"`
}

type pendingReadyTransfer struct {
	SourcePath   string `json:"sourcePath"`
	TargetPath   string `json:"targetPath"`
	Connector    string `json:"connector"`
	MangaID      string `json:"mangaId"`
	ChapterID    string `json:"chapterId"`
	Title        string `json:"title"`
	TitleKey     string `json:"titleKey"`
	ChapterTitle string `json:"chapterTitle"`
	Language     string `json:"language"`
	SizeBytes    int64  `json:"sizeBytes"`
	ModifiedNS   int64  `json:"modifiedNs"`
	PageCount    int    `json:"pageCount"`
	ApplyStatus  string `json:"applyStatus"`
}

type pendingReadyTransferReport struct {
	Plan       string                 `json:"plan"`
	Database   string                 `json:"database"`
	SourceRoot string                 `json:"sourceRoot"`
	TargetRoot string                 `json:"targetRoot"`
	Count      int                    `json:"count"`
	Bytes      int64                  `json:"bytes"`
	Items      []pendingReadyTransfer `json:"items"`
}

type pendingTrackedCopyCandidate struct {
	SourcePath   string `json:"sourcePath"`
	TargetPath   string `json:"targetPath"`
	Connector    string `json:"connector"`
	MangaID      string `json:"mangaId"`
	ChapterID    string `json:"chapterId"`
	Title        string `json:"title"`
	TitleKey     string `json:"titleKey"`
	ChapterTitle string `json:"chapterTitle"`
	Language     string `json:"language"`
}

type pendingTrackedCopyReport struct {
	Plan              string                        `json:"plan"`
	TotalSourceGroups int                           `json:"totalSourceGroups"`
	Items             []pendingTrackedCopyCandidate `json:"items"`
}

type transferConflictPageReport struct {
	Plan              string                     `json:"plan"`
	Database          string                     `json:"database"`
	Compared          int                        `json:"compared"`
	SamePageSequence  int                        `json:"samePageSequence"`
	SafeDuplicateCopy int                        `json:"safeDuplicateCopy"`
	Items             []transferConflictPageItem `json:"items"`
}

type duplicateTargetComparisonReport struct {
	Plan                      string                 `json:"plan"`
	Database                  string                 `json:"database"`
	Groups                    int                    `json:"groups"`
	Archives                  int                    `json:"archives"`
	ComparedPairs             int                    `json:"comparedPairs"`
	SamePageSequencePairs     int                    `json:"samePageSequencePairs"`
	DifferentPageContentPairs int                    `json:"differentPageContentPairs"`
	UnreadablePairs           int                    `json:"unreadablePairs"`
	Items                     []duplicateTargetGroup `json:"items"`
}

type duplicateTargetGroup struct {
	TargetPath   string                    `json:"targetPath"`
	Connector    string                    `json:"connector"`
	MangaID      string                    `json:"mangaId"`
	ChapterID    string                    `json:"chapterId"`
	Title        string                    `json:"title"`
	TitleKey     string                    `json:"titleKey"`
	ChapterTitle string                    `json:"chapterTitle"`
	Language     string                    `json:"language"`
	Archives     []duplicateTargetArchive  `json:"archives"`
	Pairs        []duplicateTargetPagePair `json:"pairs"`
}

type duplicateTargetArchive struct {
	Kind               string `json:"kind"`
	Path               string `json:"path"`
	PlannedPageCount   int    `json:"plannedPageCount,omitempty"`
	PlannedSizeBytes   int64  `json:"plannedSizeBytes,omitempty"`
	PageCount          int    `json:"pageCount"`
	SizeBytes          int64  `json:"sizeBytes"`
	PageSequenceSHA256 string `json:"pageSequenceSha256,omitempty"`
	Error              string `json:"error,omitempty"`
}

type duplicateTargetPagePair struct {
	LeftPath         string `json:"leftPath"`
	RightPath        string `json:"rightPath"`
	SamePageSequence bool   `json:"samePageSequence"`
	Reason           string `json:"reason"`
}

type trackedCopyReport struct {
	Plan              string            `json:"plan"`
	Database          string            `json:"database"`
	Scope             trackedCopyScope  `json:"scope"`
	Compared          int               `json:"compared"`
	SamePageSequence  int               `json:"samePageSequence"`
	SafeDuplicateCopy int               `json:"safeDuplicateCopy"`
	Items             []trackedCopyItem `json:"items"`
}

type trackedCopyItem struct {
	SourcePath               string `json:"sourcePath"`
	TargetPath               string `json:"targetPath"`
	Connector                string `json:"connector"`
	MangaID                  string `json:"mangaId"`
	ChapterID                string `json:"chapterId"`
	Title                    string `json:"title"`
	TitleKey                 string `json:"titleKey"`
	SourcePageCount          int    `json:"sourcePageCount"`
	TargetPageCount          int    `json:"targetPageCount"`
	SourceArchiveSHA256      string `json:"sourceArchiveSha256,omitempty"`
	SourcePageSequenceSHA256 string `json:"sourcePageSequenceSha256,omitempty"`
	TargetPageSequenceSHA256 string `json:"targetPageSequenceSha256,omitempty"`
	SourceSizeBytes          int64  `json:"sourceSizeBytes"`
	SourceModifiedNS         int64  `json:"sourceModifiedNs"`
	TargetDownloadPath       string `json:"targetDownloadPath,omitempty"`
	TargetRecordedPageCount  int    `json:"targetRecordedPageCount"`
	SamePageSequence         bool   `json:"samePageSequence"`
	SafeDuplicateCopy        bool   `json:"safeDuplicateCopy"`
	Reason                   string `json:"reason"`
}

type exactArchivePairReport struct {
	SourcePath               string `json:"sourcePath"`
	TargetPath               string `json:"targetPath"`
	SourceArchiveSHA256      string `json:"sourceArchiveSha256"`
	TargetArchiveSHA256      string `json:"targetArchiveSha256"`
	SourcePageCount          int    `json:"sourcePageCount"`
	TargetPageCount          int    `json:"targetPageCount"`
	SourcePageSequenceSHA256 string `json:"sourcePageSequenceSha256"`
	TargetPageSequenceSHA256 string `json:"targetPageSequenceSha256"`
	SameArchiveBytes         bool   `json:"sameArchiveBytes"`
	SamePageSequence         bool   `json:"samePageSequence"`
	Reason                   string `json:"reason"`
}

type trackedCopyScope string

const (
	trackedCopyScopeAlreadyTracked   trackedCopyScope = "already-tracked"
	trackedCopyScopeAppliedTransfers trackedCopyScope = "applied-transfers"
)

type trackedCopyApplyOutcome struct {
	SourcePath string `json:"sourcePath"`
	TargetPath string `json:"targetPath"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
}

type trackedCopyApplySummary struct {
	Plan          string                    `json:"plan"`
	Database      string                    `json:"database"`
	Report        string                    `json:"report"`
	Selected      int                       `json:"selected"`
	Removed       int                       `json:"removed"`
	AlreadyAbsent int                       `json:"alreadyAbsent"`
	Preserved     int                       `json:"preserved"`
	Failed        int                       `json:"failed"`
	ElapsedMS     int64                     `json:"elapsedMs,omitempty"`
	Items         []trackedCopyApplyOutcome `json:"items"`
}

type transferConflictPageItem struct {
	SourcePath               string `json:"sourcePath"`
	TargetPath               string `json:"targetPath"`
	PlanStatus               string `json:"planStatus"`
	Connector                string `json:"connector"`
	MangaID                  string `json:"mangaId"`
	ChapterID                string `json:"chapterId"`
	Title                    string `json:"title"`
	TitleKey                 string `json:"titleKey"`
	SourcePageCount          int    `json:"sourcePageCount"`
	TargetPageCount          int    `json:"targetPageCount"`
	SourceArchiveSHA256      string `json:"sourceArchiveSha256,omitempty"`
	SourcePageSequenceSHA256 string `json:"sourcePageSequenceSha256,omitempty"`
	TargetPageSequenceSHA256 string `json:"targetPageSequenceSha256,omitempty"`
	SourceStatMatchesPlan    bool   `json:"sourceStatMatchesPlan"`
	SourceHashMatchesPlan    bool   `json:"sourceHashMatchesPlan"`
	SourceHashWasRecorded    bool   `json:"sourceHashWasRecorded"`
	TargetDownloadPath       string `json:"targetDownloadPath,omitempty"`
	TargetRecordedTitleKey   string `json:"targetRecordedTitleKey,omitempty"`
	TargetRecordedPageCount  int    `json:"targetRecordedPageCount"`
	SamePageSequence         bool   `json:"samePageSequence"`
	SafeDuplicateCopy        bool   `json:"safeDuplicateCopy"`
	Reason                   string `json:"reason"`
}

type transferConflictApplyOutcome struct {
	SourcePath string `json:"sourcePath"`
	TargetPath string `json:"targetPath"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
}

type transferConflictApplySummary struct {
	Plan           string                         `json:"plan"`
	Database       string                         `json:"database"`
	Report         string                         `json:"report"`
	Selected       int                            `json:"selected"`
	Removed        int                            `json:"removed"`
	AlreadyAbsent  int                            `json:"alreadyAbsent"`
	AlreadyApplied int                            `json:"alreadyApplied"`
	Preserved      int                            `json:"preserved"`
	Failed         int                            `json:"failed"`
	ElapsedMS      int64                          `json:"elapsedMs,omitempty"`
	Items          []transferConflictApplyOutcome `json:"items"`
}

const (
	conflictApplyBlockedReason = "canonical target already exists with different contents; legacy source preserved"
	conflictApplyCompletedNote = "verified identical conflict source removed"
)

// Live library writes can hold SQLite's lock across a short download update.
// Retry for up to 3.3 seconds before leaving the source archive untouched.
const transferSQLiteBusyAttempts = 12

func reportTransferPlan(ctx context.Context, planPath string) (transferPlanReport, error) {
	if strings.TrimSpace(planPath) == "" {
		return transferPlanReport{}, errors.New("transfer plan path is required")
	}
	planPath, err := filepath.Abs(planPath)
	if err != nil {
		return transferPlanReport{}, fmt.Errorf("resolve transfer plan path: %w", err)
	}
	db, err := openReadOnly(planPath)
	if err != nil {
		return transferPlanReport{}, fmt.Errorf("open transfer plan read-only: %w", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return transferPlanReport{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return transferPlanReport{}, fmt.Errorf("transfer plan schema version is %d; report requires version 5", version)
	}
	report := transferPlanReport{Plan: planPath, PlanStatusCounts: make(map[string]int), ApplyStatusCounts: make(map[string]int)}
	if err := db.QueryRowContext(ctx, `SELECT database_path,source_root,target_root,archives FROM plan_meta WHERE id=1`).Scan(&report.Database, &report.SourceRoot, &report.TargetRoot, &report.Archives); err != nil {
		return transferPlanReport{}, fmt.Errorf("read transfer plan metadata: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(size_bytes),0) FROM transfer_items WHERE status='ready'`).Scan(&report.Ready, &report.ReadyBytes); err != nil {
		return transferPlanReport{}, fmt.Errorf("count ready transfer items: %w", err)
	}
	statusRows, err := db.QueryContext(ctx, `SELECT status,count(*) FROM transfer_items GROUP BY status ORDER BY status`)
	if err != nil {
		return transferPlanReport{}, fmt.Errorf("count transfer plan statuses: %w", err)
	}
	for statusRows.Next() {
		var status string
		var count int
		if err := statusRows.Scan(&status, &count); err != nil {
			_ = statusRows.Close()
			return transferPlanReport{}, err
		}
		report.PlanStatusCounts[status] = count
	}
	if err := statusRows.Err(); err != nil {
		_ = statusRows.Close()
		return transferPlanReport{}, err
	}
	if err := statusRows.Close(); err != nil {
		return transferPlanReport{}, err
	}
	applyRows, err := db.QueryContext(ctx, `SELECT apply_status,count(*) FROM transfer_items WHERE status='ready' GROUP BY apply_status ORDER BY apply_status`)
	if err != nil {
		return transferPlanReport{}, fmt.Errorf("count transfer apply statuses: %w", err)
	}
	for applyRows.Next() {
		var status string
		var count int
		if err := applyRows.Scan(&status, &count); err != nil {
			_ = applyRows.Close()
			return transferPlanReport{}, err
		}
		report.ApplyStatusCounts[status] = count
		switch status {
		case "applied":
			report.Applied = count
		case "blocked":
			report.Blocked = count
		case "failed":
			report.Failed = count
		case "deferred":
			report.Deferred = count
		}
	}
	if err := applyRows.Err(); err != nil {
		_ = applyRows.Close()
		return transferPlanReport{}, err
	}
	if err := applyRows.Close(); err != nil {
		return transferPlanReport{}, err
	}
	report.Pending = report.Ready - report.Applied - report.Blocked
	failureRows, err := db.QueryContext(ctx, `SELECT source_path,target_path,connector,manga_id,chapter_id,title,title_key,language,apply_status,apply_error FROM transfer_items WHERE status='ready' AND apply_status IN ('blocked','failed','deferred') AND apply_error<>'' ORDER BY apply_status,source_path`)
	if err != nil {
		return transferPlanReport{}, fmt.Errorf("read transfer failures: %w", err)
	}
	for failureRows.Next() {
		var item transferApplyFailure
		if err := failureRows.Scan(&item.SourcePath, &item.TargetPath, &item.Connector, &item.MangaID, &item.ChapterID, &item.Title, &item.TitleKey, &item.Language, &item.Status, &item.Error); err != nil {
			_ = failureRows.Close()
			return transferPlanReport{}, err
		}
		report.FailureSamples = append(report.FailureSamples, item)
	}
	if err := failureRows.Err(); err != nil {
		_ = failureRows.Close()
		return transferPlanReport{}, err
	}
	if err := failureRows.Close(); err != nil {
		return transferPlanReport{}, err
	}
	return report, nil
}

func listPendingReadyTransfers(ctx context.Context, planPath string) (pendingReadyTransferReport, error) {
	if strings.TrimSpace(planPath) == "" {
		return pendingReadyTransferReport{}, errors.New("transfer plan path is required")
	}
	planPath, err := filepath.Abs(planPath)
	if err != nil {
		return pendingReadyTransferReport{}, fmt.Errorf("resolve transfer plan path: %w", err)
	}
	db, err := openReadOnly(planPath)
	if err != nil {
		return pendingReadyTransferReport{}, fmt.Errorf("open transfer plan read-only: %w", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return pendingReadyTransferReport{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return pendingReadyTransferReport{}, fmt.Errorf("transfer plan schema version is %d; report requires version 5", version)
	}
	report := pendingReadyTransferReport{Plan: planPath}
	if err := db.QueryRowContext(ctx, `SELECT database_path,source_root,target_root FROM plan_meta WHERE id=1`).Scan(&report.Database, &report.SourceRoot, &report.TargetRoot); err != nil {
		return pendingReadyTransferReport{}, fmt.Errorf("read transfer plan metadata: %w", err)
	}
	rows, err := db.QueryContext(ctx, `SELECT source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,size_bytes,modified_ns,page_count,apply_status FROM transfer_items WHERE status='ready' AND apply_status='pending' ORDER BY source_path`)
	if err != nil {
		return pendingReadyTransferReport{}, fmt.Errorf("list pending ready transfer items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item pendingReadyTransfer
		if err := rows.Scan(&item.SourcePath, &item.TargetPath, &item.Connector, &item.MangaID, &item.ChapterID, &item.Title, &item.TitleKey, &item.ChapterTitle, &item.Language, &item.SizeBytes, &item.ModifiedNS, &item.PageCount, &item.ApplyStatus); err != nil {
			return pendingReadyTransferReport{}, fmt.Errorf("scan pending ready transfer item: %w", err)
		}
		report.Count++
		report.Bytes += item.SizeBytes
		report.Items = append(report.Items, item)
	}
	if err := rows.Err(); err != nil {
		return pendingReadyTransferReport{}, fmt.Errorf("read pending ready transfer items: %w", err)
	}
	return report, nil
}

func listPendingTrackedCopies(ctx context.Context, planPath string, limit, offset int) (pendingTrackedCopyReport, error) {
	if strings.TrimSpace(planPath) == "" {
		return pendingTrackedCopyReport{}, errors.New("transfer plan path is required")
	}
	if offset < 0 {
		return pendingTrackedCopyReport{}, errors.New("tracked-source candidate offset must be zero or greater")
	}
	if limit <= 0 {
		limit = 25
	}
	if limit > 250 {
		return pendingTrackedCopyReport{}, errors.New("tracked-source candidate limit must be between 1 and 250")
	}
	planPath, err := filepath.Abs(planPath)
	if err != nil {
		return pendingTrackedCopyReport{}, fmt.Errorf("resolve transfer plan path: %w", err)
	}
	db, err := openReadOnly(planPath)
	if err != nil {
		return pendingTrackedCopyReport{}, fmt.Errorf("open transfer plan read-only: %w", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return pendingTrackedCopyReport{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return pendingTrackedCopyReport{}, fmt.Errorf("transfer plan schema version is %d; tracked-source listing requires version 5", version)
	}
	report := pendingTrackedCopyReport{Plan: planPath, Items: make([]pendingTrackedCopyCandidate, 0, limit)}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT connector,manga_id FROM transfer_items WHERE status='already-tracked' AND apply_status='pending' GROUP BY connector,manga_id)`).Scan(&report.TotalSourceGroups); err != nil {
		return pendingTrackedCopyReport{}, fmt.Errorf("count pending tracked source groups: %w", err)
	}
	rows, err := db.QueryContext(ctx, `WITH source_groups AS (
    SELECT connector,manga_id,MIN(source_path) AS source_path
    FROM transfer_items
    WHERE status='already-tracked' AND apply_status='pending'
    GROUP BY connector,manga_id
)
SELECT items.source_path,items.target_path,items.connector,items.manga_id,items.chapter_id,items.title,items.title_key,items.chapter_title,items.language
FROM source_groups
JOIN transfer_items AS items
  ON items.connector=source_groups.connector
 AND items.manga_id=source_groups.manga_id
 AND items.source_path=source_groups.source_path
WHERE items.status='already-tracked' AND items.apply_status='pending'
ORDER BY LOWER(items.title),items.connector,items.manga_id
LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return pendingTrackedCopyReport{}, fmt.Errorf("list bounded tracked-source candidates: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item pendingTrackedCopyCandidate
		if err := rows.Scan(&item.SourcePath, &item.TargetPath, &item.Connector, &item.MangaID, &item.ChapterID, &item.Title, &item.TitleKey, &item.ChapterTitle, &item.Language); err != nil {
			return pendingTrackedCopyReport{}, fmt.Errorf("scan tracked-source candidate: %w", err)
		}
		report.Items = append(report.Items, item)
	}
	if err := rows.Err(); err != nil {
		return pendingTrackedCopyReport{}, fmt.Errorf("read tracked-source candidates: %w", err)
	}
	return report, nil
}

func compareBlockedPageConflicts(ctx context.Context, planPath string) (transferConflictPageReport, error) {
	if strings.TrimSpace(planPath) == "" {
		return transferConflictPageReport{}, errors.New("transfer plan path is required")
	}
	planPath, err := filepath.Abs(planPath)
	if err != nil {
		return transferConflictPageReport{}, fmt.Errorf("resolve transfer plan path: %w", err)
	}
	planDB, err := openReadOnly(planPath)
	if err != nil {
		return transferConflictPageReport{}, fmt.Errorf("open transfer plan read-only: %w", err)
	}
	defer planDB.Close()
	var version int
	if err := planDB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return transferConflictPageReport{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return transferConflictPageReport{}, fmt.Errorf("transfer plan schema version is %d; conflict comparison requires version 5", version)
	}
	report := transferConflictPageReport{Plan: planPath}
	var sourceRoot, targetRoot string
	if err := planDB.QueryRowContext(ctx, `SELECT database_path,source_root,target_root FROM plan_meta WHERE id=1`).Scan(&report.Database, &sourceRoot, &targetRoot); err != nil {
		return transferConflictPageReport{}, fmt.Errorf("read transfer plan roots: %w", err)
	}
	for label, path := range map[string]*string{"database": &report.Database, "source root": &sourceRoot, "target root": &targetRoot} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return transferConflictPageReport{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	library, err := openReadOnly(report.Database)
	if err != nil {
		return transferConflictPageReport{}, fmt.Errorf("open library read-only: %w", err)
	}
	defer library.Close()
	rows, err := planDB.QueryContext(ctx, `SELECT source_path,target_path,status,connector,manga_id,chapter_id,title,title_key,size_bytes,modified_ns,page_count,content_hash FROM transfer_items WHERE (status='ready' AND apply_status='blocked' AND apply_error=?) OR (status='blocked-target-exists' AND apply_status='pending') ORDER BY source_path`, conflictApplyBlockedReason)
	if err != nil {
		return transferConflictPageReport{}, fmt.Errorf("read existing-target conflicts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item transferConflictPageItem
		var sizeBytes, modifiedNS int64
		var plannedPages int
		var plannedSourceHash string
		if err := rows.Scan(&item.SourcePath, &item.TargetPath, &item.PlanStatus, &item.Connector, &item.MangaID, &item.ChapterID, &item.Title, &item.TitleKey, &sizeBytes, &modifiedNS, &plannedPages, &plannedSourceHash); err != nil {
			return report, fmt.Errorf("scan existing-target conflict: %w", err)
		}
		report.Compared++
		if !pathWithinRoot(item.SourcePath, sourceRoot) || !pathWithinRoot(item.TargetPath, targetRoot) {
			item.Reason = "source or target path escapes its reviewed root; preserve source"
			report.Items = append(report.Items, item)
			continue
		}
		sourceInfo, sourceErr := os.Lstat(item.SourcePath)
		targetInfo, targetErr := os.Lstat(item.TargetPath)
		item.SourceStatMatchesPlan = sourceErr == nil && sourceInfo.Mode().IsRegular() && sourceInfo.Mode()&os.ModeSymlink == 0 && sourceInfo.Size() == sizeBytes && sourceInfo.ModTime().UnixNano() == modifiedNS
		if sourceErr == nil && item.SourceStatMatchesPlan {
			item.SourceArchiveSHA256, sourceErr = hashArchive(item.SourcePath)
			item.SourceHashWasRecorded = plannedSourceHash != ""
			item.SourceHashMatchesPlan = sourceErr == nil && ((item.PlanStatus == "blocked-target-exists" && plannedSourceHash == "") || item.SourceArchiveSHA256 == plannedSourceHash)
		}
		if sourceErr == nil && item.SourceStatMatchesPlan && item.SourceHashMatchesPlan {
			item.SourcePageSequenceSHA256, item.SourcePageCount, sourceErr = archivePageSequenceDigest(item.SourcePath)
		}
		if targetErr == nil && targetInfo.Mode().IsRegular() && targetInfo.Mode()&os.ModeSymlink == 0 {
			item.TargetPageSequenceSHA256, item.TargetPageCount, targetErr = archivePageSequenceDigest(item.TargetPath)
		} else if targetErr == nil {
			targetErr = errors.New("target is not a regular file")
		}
		item.SamePageSequence = sourceErr == nil && targetErr == nil && item.SourcePageCount > 0 && item.SourcePageCount == item.TargetPageCount && item.SourcePageCount == plannedPages && item.SourcePageSequenceSHA256 == item.TargetPageSequenceSHA256
		var recordedPath string
		dbErr := library.QueryRowContext(ctx, `SELECT title_key,download_path,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.Connector, item.MangaID, item.TitleKey).Scan(&item.TargetRecordedTitleKey, &recordedPath, &item.TargetRecordedPageCount)
		if errors.Is(dbErr, sql.ErrNoRows) {
			dbErr = library.QueryRowContext(ctx, `SELECT title_key,download_path,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? AND download_path=? ORDER BY title_key LIMIT 1`, item.Connector, item.MangaID, item.TargetPath).Scan(&item.TargetRecordedTitleKey, &recordedPath, &item.TargetRecordedPageCount)
		}
		if dbErr == nil {
			item.TargetDownloadPath = recordedPath
		}
		item.SafeDuplicateCopy = item.SourceStatMatchesPlan && item.SourceHashMatchesPlan && item.SamePageSequence && dbErr == nil && filepath.Clean(recordedPath) == filepath.Clean(item.TargetPath) && item.TargetRecordedPageCount == item.TargetPageCount
		switch {
		case sourceErr != nil:
			item.Reason = "legacy source unavailable or unreadable; preserve source"
		case targetErr != nil:
			item.Reason = "canonical target unavailable or unreadable; preserve source"
		case !item.SourceStatMatchesPlan:
			item.Reason = "legacy source changed since plan creation; preserve source"
		case !item.SourceHashMatchesPlan:
			item.Reason = "legacy source archive hash differs from the plan or could not be captured; preserve source"
		case !item.SamePageSequence:
			item.Reason = "reader page count or ordered page bytes differ; preserve source"
		case dbErr != nil:
			item.Reason = "exact downloaded-chapter database row is missing; preserve source"
		case filepath.Clean(recordedPath) != filepath.Clean(item.TargetPath):
			item.Reason = "database row points to another archive path; preserve source"
		case item.TargetRecordedPageCount != item.TargetPageCount:
			item.Reason = "database page count differs from canonical target; preserve source"
		default:
			item.Reason = "reader pages match and the database points to the canonical target; safe duplicate copy"
		}
		if item.SamePageSequence {
			report.SamePageSequence++
		}
		if item.SafeDuplicateCopy {
			report.SafeDuplicateCopy++
		}
		report.Items = append(report.Items, item)
	}
	if err := rows.Err(); err != nil {
		return report, fmt.Errorf("read existing-target conflicts: %w", err)
	}
	return report, nil
}

func compareDuplicateTargetGroups(ctx context.Context, planPath string) (duplicateTargetComparisonReport, error) {
	if strings.TrimSpace(planPath) == "" {
		return duplicateTargetComparisonReport{}, errors.New("transfer plan path is required")
	}
	planPath, err := filepath.Abs(planPath)
	if err != nil {
		return duplicateTargetComparisonReport{}, fmt.Errorf("resolve transfer plan path: %w", err)
	}
	planDB, err := openReadOnly(planPath)
	if err != nil {
		return duplicateTargetComparisonReport{}, fmt.Errorf("open transfer plan read-only: %w", err)
	}
	defer planDB.Close()
	var version int
	if err := planDB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return duplicateTargetComparisonReport{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return duplicateTargetComparisonReport{}, fmt.Errorf("transfer plan schema version is %d; duplicate-target comparison requires version 5", version)
	}
	report := duplicateTargetComparisonReport{Plan: planPath, Items: make([]duplicateTargetGroup, 0)}
	var sourceRoot, targetRoot string
	if err := planDB.QueryRowContext(ctx, `SELECT database_path,source_root,target_root FROM plan_meta WHERE id=1`).Scan(&report.Database, &sourceRoot, &targetRoot); err != nil {
		return duplicateTargetComparisonReport{}, fmt.Errorf("read transfer plan roots: %w", err)
	}
	for label, path := range map[string]*string{"database": &report.Database, "source root": &sourceRoot, "target root": &targetRoot} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return duplicateTargetComparisonReport{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	rows, err := planDB.QueryContext(ctx, `SELECT source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,size_bytes,page_count
FROM transfer_items WHERE status='blocked-duplicate-target' AND apply_status='pending'
ORDER BY target_path,source_path`)
	if err != nil {
		return duplicateTargetComparisonReport{}, fmt.Errorf("read duplicate-target groups: %w", err)
	}
	groups := make(map[string]*duplicateTargetGroup)
	var targetOrder []string
	for rows.Next() {
		var sourcePath, targetPath, connector, mangaID, chapterID, title, titleKey, chapterTitle, language string
		var sizeBytes int64
		var plannedPages int
		if err := rows.Scan(&sourcePath, &targetPath, &connector, &mangaID, &chapterID, &title, &titleKey, &chapterTitle, &language, &sizeBytes, &plannedPages); err != nil {
			_ = rows.Close()
			return duplicateTargetComparisonReport{}, fmt.Errorf("scan duplicate-target group: %w", err)
		}
		group, ok := groups[targetPath]
		if !ok {
			group = &duplicateTargetGroup{TargetPath: targetPath, Connector: connector, MangaID: mangaID, ChapterID: chapterID, Title: title, TitleKey: titleKey, ChapterTitle: chapterTitle, Language: language, Archives: make([]duplicateTargetArchive, 0, 3), Pairs: make([]duplicateTargetPagePair, 0)}
			groups[targetPath] = group
			targetOrder = append(targetOrder, targetPath)
		}
		item := inspectDuplicateTargetArchive("legacy-source", sourcePath, sourceRoot, plannedPages)
		item.PlannedSizeBytes = sizeBytes
		group.Archives = append(group.Archives, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return duplicateTargetComparisonReport{}, fmt.Errorf("read duplicate-target groups: %w", err)
	}
	if err := rows.Close(); err != nil {
		return duplicateTargetComparisonReport{}, err
	}
	sort.Strings(targetOrder)
	for _, targetPath := range targetOrder {
		group := groups[targetPath]
		sort.Slice(group.Archives, func(i, j int) bool { return group.Archives[i].Path < group.Archives[j].Path })
		if pathWithinRoot(targetPath, targetRoot) {
			if _, err := os.Lstat(targetPath); err == nil {
				group.Archives = append(group.Archives, inspectDuplicateTargetArchive("canonical-target", targetPath, targetRoot, 0))
			} else if !errors.Is(err, os.ErrNotExist) {
				group.Archives = append(group.Archives, duplicateTargetArchive{Kind: "canonical-target", Path: targetPath, Error: err.Error()})
			}
		} else {
			group.Archives = append(group.Archives, duplicateTargetArchive{Kind: "canonical-target", Path: targetPath, Error: "canonical target escapes the planned root"})
		}
		for left := 0; left < len(group.Archives); left++ {
			for right := left + 1; right < len(group.Archives); right++ {
				leftItem, rightItem := group.Archives[left], group.Archives[right]
				comparison := duplicateTargetPagePair{LeftPath: leftItem.Path, RightPath: rightItem.Path}
				report.ComparedPairs++
				switch {
				case leftItem.Error != "" || rightItem.Error != "":
					comparison.Reason = "one or both archives could not be read; preserve all files"
					report.UnreadablePairs++
				case leftItem.PageCount > 0 && leftItem.PageCount == rightItem.PageCount && leftItem.PageSequenceSHA256 == rightItem.PageSequenceSHA256:
					comparison.SamePageSequence = true
					comparison.Reason = "exact same ordered image bytes; review before any duplicate cleanup"
					report.SamePageSequencePairs++
				default:
					comparison.Reason = "page count or ordered image bytes differ; preserve both"
					report.DifferentPageContentPairs++
				}
				group.Pairs = append(group.Pairs, comparison)
			}
		}
		report.Archives += len(group.Archives)
		report.Items = append(report.Items, *group)
	}
	report.Groups = len(report.Items)
	return report, nil
}

func inspectDuplicateTargetArchive(kind, path, root string, plannedPages int) duplicateTargetArchive {
	item := duplicateTargetArchive{Kind: kind, Path: path, PlannedPageCount: plannedPages}
	if !pathWithinRoot(path, root) {
		item.Error = "archive path escapes the planned root"
		return item
	}
	info, err := os.Lstat(path)
	if err != nil {
		item.Error = err.Error()
		return item
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !resolvedPathWithinRoot(path, root) {
		item.Error = "archive is not a regular file within the planned root"
		return item
	}
	item.SizeBytes = info.Size()
	item.PageSequenceSHA256, item.PageCount, err = archivePageSequenceDigest(path)
	if err != nil {
		item.Error = err.Error()
	}
	return item
}

func writeDuplicateTargetComparisonReport(path string, report duplicateTargetComparisonReport) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("duplicate-target report path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve duplicate-target report path: %w", err)
	}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect duplicate-target report directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("duplicate-target report directory is not a regular directory")
	}
	temp, err := os.CreateTemp(dir, ".duplicate-target-report-*")
	if err != nil {
		return fmt.Errorf("create duplicate-target report staging file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("set duplicate-target report permissions: %w", err)
	}
	if err := json.NewEncoder(temp).Encode(report); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write duplicate-target report: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync duplicate-target report: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close duplicate-target report: %w", err)
	}
	if err := os.Link(tempPath, path); err != nil {
		return fmt.Errorf("publish duplicate-target report without overwriting an existing report: %w", err)
	}
	return nil
}

func compareTrackedPageCopies(ctx context.Context, planPath, exactSourcePath string, scope trackedCopyScope) (trackedCopyReport, error) {
	if strings.TrimSpace(planPath) == "" {
		return trackedCopyReport{}, errors.New("transfer plan path is required")
	}
	if scope != trackedCopyScopeAlreadyTracked && scope != trackedCopyScopeAppliedTransfers {
		return trackedCopyReport{}, fmt.Errorf("unsupported tracked-copy comparison scope %q", scope)
	}
	planPath, err := filepath.Abs(planPath)
	if err != nil {
		return trackedCopyReport{}, fmt.Errorf("resolve transfer plan path: %w", err)
	}
	if strings.TrimSpace(exactSourcePath) != "" {
		exactSourcePath, err = filepath.Abs(exactSourcePath)
		if err != nil {
			return trackedCopyReport{}, fmt.Errorf("resolve tracked source path: %w", err)
		}
	}
	planDB, err := openReadOnly(planPath)
	if err != nil {
		return trackedCopyReport{}, fmt.Errorf("open transfer plan read-only: %w", err)
	}
	defer planDB.Close()
	var version int
	if err := planDB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return trackedCopyReport{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return trackedCopyReport{}, fmt.Errorf("transfer plan schema version is %d; tracked-copy comparison requires version 5", version)
	}
	report := trackedCopyReport{Plan: planPath, Scope: scope}
	var sourceRoot, targetRoot string
	if err := planDB.QueryRowContext(ctx, `SELECT database_path,source_root,target_root FROM plan_meta WHERE id=1`).Scan(&report.Database, &sourceRoot, &targetRoot); err != nil {
		return trackedCopyReport{}, fmt.Errorf("read transfer plan roots: %w", err)
	}
	for label, path := range map[string]*string{"database": &report.Database, "source root": &sourceRoot, "target root": &targetRoot} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return trackedCopyReport{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	library, err := openReadOnly(report.Database)
	if err != nil {
		return trackedCopyReport{}, fmt.Errorf("open library read-only: %w", err)
	}
	defer library.Close()
	query := `SELECT source_path,connector,manga_id,chapter_id,title,title_key FROM transfer_items WHERE status='already-tracked' AND apply_status='pending'`
	if scope == trackedCopyScopeAppliedTransfers {
		query = `SELECT source_path,connector,manga_id,chapter_id,title,title_key FROM transfer_items WHERE status='ready' AND apply_status='applied'`
	}
	args := make([]any, 0, 1)
	if exactSourcePath != "" {
		query += ` AND source_path=?`
		args = append(args, exactSourcePath)
	}
	query += ` ORDER BY source_path`
	rows, err := planDB.QueryContext(ctx, query, args...)
	if err != nil {
		return report, fmt.Errorf("read selected legacy archives: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item trackedCopyItem
		if err := rows.Scan(&item.SourcePath, &item.Connector, &item.MangaID, &item.ChapterID, &item.Title, &item.TitleKey); err != nil {
			return report, fmt.Errorf("scan selected legacy archive: %w", err)
		}
		report.Compared++
		if !pathWithinRoot(item.SourcePath, sourceRoot) {
			item.Reason = "legacy source escapes its planned root; preserve source"
			report.Items = append(report.Items, item)
			continue
		}
		sourceInfo, sourceErr := os.Lstat(item.SourcePath)
		if sourceErr == nil && (!sourceInfo.Mode().IsRegular() || sourceInfo.Mode()&os.ModeSymlink != 0 || !resolvedPathWithinRoot(item.SourcePath, sourceRoot)) {
			sourceErr = errors.New("legacy source is not a regular file within the planned root")
		}
		if sourceErr == nil {
			item.SourceSizeBytes = sourceInfo.Size()
			item.SourceModifiedNS = sourceInfo.ModTime().UnixNano()
			item.SourceArchiveSHA256, sourceErr = hashArchive(item.SourcePath)
		}
		if sourceErr == nil {
			item.SourcePageSequenceSHA256, item.SourcePageCount, sourceErr = archivePageSequenceDigest(item.SourcePath)
		}
		var dbErr error
		if sourceErr == nil {
			dbErr = library.QueryRowContext(ctx, `SELECT download_path,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.Connector, item.MangaID, item.TitleKey).Scan(&item.TargetDownloadPath, &item.TargetRecordedPageCount)
		}
		if dbErr == nil && sourceErr == nil {
			item.TargetPath = item.TargetDownloadPath
			if !pathWithinRoot(item.TargetPath, targetRoot) {
				dbErr = errors.New("canonical download escapes its planned root")
			} else if targetInfo, targetErr := os.Lstat(item.TargetPath); targetErr != nil {
				dbErr = targetErr
			} else if !targetInfo.Mode().IsRegular() || targetInfo.Mode()&os.ModeSymlink != 0 || !resolvedPathWithinRoot(item.TargetPath, targetRoot) {
				dbErr = errors.New("canonical download is not a regular file within the planned root")
			} else {
				item.TargetPageSequenceSHA256, item.TargetPageCount, dbErr = archivePageSequenceDigest(item.TargetPath)
			}
		}
		item.SamePageSequence = sourceErr == nil && dbErr == nil && item.SourcePageCount > 0 && item.SourcePageCount == item.TargetPageCount && item.SourcePageSequenceSHA256 == item.TargetPageSequenceSHA256
		item.SafeDuplicateCopy = item.SamePageSequence && item.TargetRecordedPageCount == item.TargetPageCount && filepath.Clean(item.TargetDownloadPath) == filepath.Clean(item.TargetPath)
		switch {
		case sourceErr != nil:
			item.Reason = "legacy source unavailable or unreadable; preserve source"
		case dbErr != nil:
			item.Reason = "canonical download unavailable or unreadable; preserve source"
		case !item.SamePageSequence:
			item.Reason = "reader page count or ordered page bytes differ; preserve source"
		case item.TargetRecordedPageCount != item.TargetPageCount:
			item.Reason = "database page count differs from canonical archive; preserve source"
		default:
			item.Reason = "ordered reader pages match the existing canonical download; safe duplicate copy"
		}
		if item.SamePageSequence {
			report.SamePageSequence++
		}
		if item.SafeDuplicateCopy {
			report.SafeDuplicateCopy++
		}
		report.Items = append(report.Items, item)
	}
	if err := rows.Err(); err != nil {
		return report, fmt.Errorf("read selected legacy archives: %w", err)
	}
	if exactSourcePath != "" && report.Compared == 0 {
		if scope == trackedCopyScopeAppliedTransfers {
			return trackedCopyReport{}, errors.New("no applied transfer matches the exact source path")
		}
		return trackedCopyReport{}, errors.New("no pending tracked archive matches the exact source path")
	}
	return report, nil
}

func writeTrackedCopyReportFile(path string, report trackedCopyReport) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("tracked-copy report path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve tracked-copy report path: %w", err)
	}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect tracked-copy report directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("tracked-copy report directory is not a regular directory")
	}
	temp, err := os.CreateTemp(dir, ".tracked-copy-report-*")
	if err != nil {
		return fmt.Errorf("create tracked-copy report staging file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("set tracked-copy report permissions: %w", err)
	}
	if err := json.NewEncoder(temp).Encode(report); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write tracked-copy report: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync tracked-copy report: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close tracked-copy report: %w", err)
	}
	if err := os.Link(tempPath, path); err != nil {
		return fmt.Errorf("publish tracked-copy report without overwriting an existing report: %w", err)
	}
	return nil
}

func writeExactArchivePairReport(path string, report exactArchivePairReport) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("archive-pair report path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve archive-pair report path: %w", err)
	}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect archive-pair report directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("archive-pair report directory is not a regular directory")
	}
	temp, err := os.CreateTemp(dir, ".archive-pair-report-*")
	if err != nil {
		return fmt.Errorf("create archive-pair report staging file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("set archive-pair report permissions: %w", err)
	}
	if err := json.NewEncoder(temp).Encode(report); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write archive-pair report: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync archive-pair report: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close archive-pair report: %w", err)
	}
	if err := os.Link(tempPath, path); err != nil {
		return fmt.Errorf("publish archive-pair report without overwriting an existing report: %w", err)
	}
	return nil
}

func applyReviewedTrackedDuplicates(ctx context.Context, planPath, reportPath string) (trackedCopyApplySummary, error) {
	if strings.TrimSpace(planPath) == "" || strings.TrimSpace(reportPath) == "" {
		return trackedCopyApplySummary{}, errors.New("transfer plan and tracked-copy report are required")
	}
	var err error
	for label, path := range map[string]*string{"plan": &planPath, "tracked-copy report": &reportPath} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return trackedCopyApplySummary{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
		info, err := os.Lstat(*path)
		if err != nil {
			return trackedCopyApplySummary{}, fmt.Errorf("inspect %s: %w", label, err)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return trackedCopyApplySummary{}, fmt.Errorf("%s is not a regular non-symlink file", label)
		}
	}
	if planPath == reportPath {
		return trackedCopyApplySummary{}, errors.New("tracked-copy report cannot be the transfer plan")
	}
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return trackedCopyApplySummary{}, fmt.Errorf("read tracked-copy report: %w", err)
	}
	var reviewed trackedCopyReport
	if err := json.Unmarshal(data, &reviewed); err != nil {
		return trackedCopyApplySummary{}, fmt.Errorf("decode tracked-copy report: %w", err)
	}
	if filepath.Clean(reviewed.Plan) != planPath || (reviewed.Scope != "" && reviewed.Scope != trackedCopyScopeAlreadyTracked) || reviewed.Compared != len(reviewed.Items) {
		return trackedCopyApplySummary{}, errors.New("tracked-copy report does not match this complete transfer plan")
	}
	var sameCount, safeCount int
	selected := make(map[string]trackedCopyItem, len(reviewed.Items))
	for _, item := range reviewed.Items {
		if _, exists := selected[filepath.Clean(item.SourcePath)]; exists {
			return trackedCopyApplySummary{}, fmt.Errorf("tracked-copy report repeats source path %q", item.SourcePath)
		}
		selected[filepath.Clean(item.SourcePath)] = item
		if item.SamePageSequence {
			sameCount++
		}
		if item.SafeDuplicateCopy {
			if !item.SamePageSequence || item.SourcePageCount < 1 || item.SourcePageCount != item.TargetPageCount || item.SourceArchiveSHA256 == "" || item.SourcePageSequenceSHA256 == "" || item.SourcePageSequenceSHA256 != item.TargetPageSequenceSHA256 || item.SourceSizeBytes < 0 || item.SourceModifiedNS <= 0 || item.TargetDownloadPath == "" {
				return trackedCopyApplySummary{}, fmt.Errorf("tracked-copy report contains an incomplete verified duplicate %q", item.SourcePath)
			}
			safeCount++
		}
	}
	if sameCount != reviewed.SamePageSequence || safeCount != reviewed.SafeDuplicateCopy {
		return trackedCopyApplySummary{}, errors.New("tracked-copy report summary does not match its item list")
	}

	planDB, err := sql.Open("sqlite", planPath)
	if err != nil {
		return trackedCopyApplySummary{}, fmt.Errorf("open transfer plan: %w", err)
	}
	planDB.SetMaxOpenConns(1)
	defer planDB.Close()
	var version int
	if err := planDB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return trackedCopyApplySummary{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return trackedCopyApplySummary{}, fmt.Errorf("transfer plan schema version is %d; tracked-copy cleanup requires version 5", version)
	}
	summary := trackedCopyApplySummary{Plan: planPath, Report: reportPath, Selected: safeCount}
	var sourceRoot, targetRoot string
	if err := planDB.QueryRowContext(ctx, `SELECT database_path,source_root,target_root FROM plan_meta WHERE id=1`).Scan(&summary.Database, &sourceRoot, &targetRoot); err != nil {
		return trackedCopyApplySummary{}, fmt.Errorf("read transfer plan roots: %w", err)
	}
	for label, path := range map[string]*string{"database": &summary.Database, "source root": &sourceRoot, "target root": &targetRoot} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return trackedCopyApplySummary{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	if filepath.Clean(reviewed.Database) != filepath.Clean(summary.Database) {
		return trackedCopyApplySummary{}, errors.New("tracked-copy report belongs to a different library database")
	}
	library, err := openReadOnly(summary.Database)
	if err != nil {
		return trackedCopyApplySummary{}, fmt.Errorf("open library read-only: %w", err)
	}
	defer library.Close()

	for _, item := range reviewed.Items {
		outcome := trackedCopyApplyOutcome{SourcePath: item.SourcePath, TargetPath: item.TargetPath}
		if !item.SafeDuplicateCopy {
			outcome.Status = "preserved"
			outcome.Reason = item.Reason
			summary.Preserved++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		var status, applyStatus, connector, mangaID, chapterID, title, titleKey string
		if err := planDB.QueryRowContext(ctx, `SELECT status,apply_status,connector,manga_id,chapter_id,title,title_key FROM transfer_items WHERE source_path=?`, item.SourcePath).Scan(&status, &applyStatus, &connector, &mangaID, &chapterID, &title, &titleKey); err != nil {
			outcome.Status = "preserved"
			outcome.Reason = "transfer plan row is missing or unreadable"
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		if status != "already-tracked" || connector != item.Connector || mangaID != item.MangaID || chapterID != item.ChapterID || title != item.Title || titleKey != item.TitleKey || (applyStatus != "pending" && applyStatus != "applied") {
			outcome.Status = "preserved"
			outcome.Reason = "transfer plan identity or apply state changed since comparison"
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		if err := validateTrackedDuplicateTarget(ctx, library, targetRoot, item); err != nil {
			outcome.Status = "preserved"
			outcome.Reason = err.Error()
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		sourceExists, sourceErr := validateTrackedDuplicateSource(sourceRoot, item)
		if sourceErr != nil {
			outcome.Status = "preserved"
			outcome.Reason = sourceErr.Error()
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		if applyStatus == "applied" || !sourceExists {
			if sourceExists {
				outcome.Status = "preserved"
				outcome.Reason = "transfer plan says duplicate was removed but the source still exists"
				summary.Failed++
			} else {
				outcome.Status = "already-absent"
				outcome.Reason = "exact duplicate copy is already absent; canonical download remains verified"
				summary.AlreadyAbsent++
				if applyStatus == "pending" {
					if _, err := planDB.ExecContext(ctx, `UPDATE transfer_items SET apply_status='applied',apply_error='exact duplicate copy already absent; canonical target preserved' WHERE source_path=? AND status='already-tracked' AND apply_status='pending'`, item.SourcePath); err != nil {
						outcome.Status = "preserved"
						outcome.Reason = fmt.Sprintf("duplicate already absent, but could not record plan state: %v", err)
						summary.Failed++
					}
				}
			}
			summary.Items = append(summary.Items, outcome)
			continue
		}
		if err := os.Remove(item.SourcePath); err != nil {
			outcome.Status = "preserved"
			outcome.Reason = fmt.Sprintf("remove exact duplicate source: %v", err)
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		if _, err := planDB.ExecContext(ctx, `UPDATE transfer_items SET apply_status='applied',apply_error='exact duplicate copy removed; canonical target preserved' WHERE source_path=? AND status='already-tracked' AND apply_status='pending'`, item.SourcePath); err != nil {
			outcome.Status = "removed-plan-update-failed"
			outcome.Reason = fmt.Sprintf("exact duplicate source was removed, but plan update failed: %v", err)
			summary.Removed++
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		outcome.Status = "removed"
		outcome.Reason = "exact duplicate source removed; canonical archive and library reading state preserved"
		summary.Removed++
		summary.Items = append(summary.Items, outcome)
	}
	return summary, nil
}

func validateTrackedDuplicateTarget(ctx context.Context, library *sql.DB, targetRoot string, item trackedCopyItem) error {
	if !pathWithinRoot(item.TargetPath, targetRoot) || filepath.Clean(item.TargetDownloadPath) != filepath.Clean(item.TargetPath) {
		return errors.New("canonical target path no longer matches the reviewed report")
	}
	targetInfo, err := os.Lstat(item.TargetPath)
	if err != nil {
		return fmt.Errorf("inspect canonical target: %w", err)
	}
	if !targetInfo.Mode().IsRegular() || targetInfo.Mode()&os.ModeSymlink != 0 || !resolvedPathWithinRoot(item.TargetPath, targetRoot) {
		return errors.New("canonical target is not a regular file within its planned root")
	}
	digest, pageCount, err := archivePageSequenceDigest(item.TargetPath)
	if err != nil {
		return fmt.Errorf("read canonical target pages: %w", err)
	}
	if pageCount != item.TargetPageCount || digest != item.TargetPageSequenceSHA256 {
		return errors.New("canonical target page sequence changed since comparison")
	}
	var recordedPath string
	var recordedPageCount int
	if err := library.QueryRowContext(ctx, `SELECT download_path,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.Connector, item.MangaID, item.TitleKey).Scan(&recordedPath, &recordedPageCount); err != nil {
		return fmt.Errorf("read exact canonical download row: %w", err)
	}
	if filepath.Clean(recordedPath) != filepath.Clean(item.TargetPath) || recordedPageCount != item.TargetRecordedPageCount || recordedPageCount != item.TargetPageCount {
		return errors.New("live database no longer points to the exact reviewed canonical target")
	}
	return nil
}

func validateTrackedDuplicateSource(sourceRoot string, item trackedCopyItem) (bool, error) {
	if !pathWithinRoot(item.SourcePath, sourceRoot) {
		return false, errors.New("legacy source escapes its planned root")
	}
	info, err := os.Lstat(item.SourcePath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect legacy source: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !resolvedPathWithinRoot(item.SourcePath, sourceRoot) {
		return false, errors.New("legacy source is not a regular file within its planned root")
	}
	if info.Size() != item.SourceSizeBytes || info.ModTime().UnixNano() != item.SourceModifiedNS {
		return false, errors.New("legacy source size or modification time changed since comparison")
	}
	hash, err := hashArchive(item.SourcePath)
	if err != nil {
		return false, fmt.Errorf("hash legacy source: %w", err)
	}
	if hash != item.SourceArchiveSHA256 {
		return false, errors.New("legacy source archive hash changed since comparison")
	}
	digest, pageCount, err := archivePageSequenceDigest(item.SourcePath)
	if err != nil {
		return false, fmt.Errorf("read legacy source pages: %w", err)
	}
	if pageCount != item.SourcePageCount || digest != item.SourcePageSequenceSHA256 {
		return false, errors.New("legacy source page sequence changed since comparison")
	}
	return true, nil
}

func archivePageSequenceDigest(path string) (string, int, error) {
	return domain.ArchivePageSequenceDigest(path)
}

func compareExactArchivePairPaths(sourcePath, targetPath string) (exactArchivePairReport, error) {
	if strings.TrimSpace(sourcePath) == "" || strings.TrimSpace(targetPath) == "" {
		return exactArchivePairReport{}, errors.New("two exact archive paths are required")
	}
	var report exactArchivePairReport
	for label, path := range map[string]*string{"source archive": &sourcePath, "target archive": &targetPath} {
		absolutePath, err := filepath.Abs(strings.TrimSpace(*path))
		if err != nil {
			return exactArchivePairReport{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
		info, err := os.Lstat(absolutePath)
		if err != nil {
			return exactArchivePairReport{}, fmt.Errorf("inspect %s: %w", label, err)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return exactArchivePairReport{}, fmt.Errorf("%s is not a regular non-symlink file", label)
		}
		*path = absolutePath
	}
	report.SourcePath = sourcePath
	report.TargetPath = targetPath
	var err error
	report.SourceArchiveSHA256, err = hashArchive(sourcePath)
	if err != nil {
		return exactArchivePairReport{}, fmt.Errorf("hash source archive: %w", err)
	}
	report.TargetArchiveSHA256, err = hashArchive(targetPath)
	if err != nil {
		return exactArchivePairReport{}, fmt.Errorf("hash target archive: %w", err)
	}
	report.SourcePageSequenceSHA256, report.SourcePageCount, err = archivePageSequenceDigest(sourcePath)
	if err != nil {
		return exactArchivePairReport{}, fmt.Errorf("read source archive page sequence: %w", err)
	}
	report.TargetPageSequenceSHA256, report.TargetPageCount, err = archivePageSequenceDigest(targetPath)
	if err != nil {
		return exactArchivePairReport{}, fmt.Errorf("read target archive page sequence: %w", err)
	}
	report.SameArchiveBytes = report.SourceArchiveSHA256 == report.TargetArchiveSHA256
	report.SamePageSequence = report.SourcePageCount > 0 && report.SourcePageCount == report.TargetPageCount && report.SourcePageSequenceSHA256 == report.TargetPageSequenceSHA256
	switch {
	case report.SourcePageCount == 0 || report.TargetPageCount == 0:
		report.Reason = "one or both archives contain no recognized reader pages; preserve both"
	case report.SourcePageCount != report.TargetPageCount:
		report.Reason = "reader page counts differ; preserve both"
	case !report.SamePageSequence:
		report.Reason = "ordered reader page bytes differ; preserve both"
	case report.SameArchiveBytes:
		report.Reason = "archive bytes and ordered reader pages match"
	default:
		report.Reason = "ordered reader page count and bytes match; archive packaging differs"
	}
	return report, nil
}

func applyReviewedConflictDuplicates(ctx context.Context, planPath, reportPath string) (transferConflictApplySummary, error) {
	if strings.TrimSpace(planPath) == "" || strings.TrimSpace(reportPath) == "" {
		return transferConflictApplySummary{}, errors.New("transfer plan and reviewed conflict report are required")
	}
	var err error
	for label, path := range map[string]*string{"plan": &planPath, "conflict report": &reportPath} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return transferConflictApplySummary{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	for label, path := range map[string]string{"plan": planPath, "conflict report": reportPath} {
		info, err := os.Lstat(path)
		if err != nil {
			return transferConflictApplySummary{}, fmt.Errorf("inspect %s: %w", label, err)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return transferConflictApplySummary{}, fmt.Errorf("%s is not a regular file", label)
		}
	}
	reportBytes, err := os.ReadFile(reportPath)
	if err != nil {
		return transferConflictApplySummary{}, fmt.Errorf("read reviewed conflict report: %w", err)
	}
	var reviewed transferConflictPageReport
	if err := json.Unmarshal(reportBytes, &reviewed); err != nil {
		return transferConflictApplySummary{}, fmt.Errorf("decode reviewed conflict report: %w", err)
	}
	if filepath.Clean(reviewed.Plan) != planPath {
		return transferConflictApplySummary{}, errors.New("reviewed conflict report belongs to a different transfer plan")
	}
	if len(reviewed.Items) == 0 || reviewed.Compared != len(reviewed.Items) {
		return transferConflictApplySummary{}, errors.New("reviewed conflict report is incomplete")
	}
	selected := make(map[string]transferConflictPageItem, reviewed.SafeDuplicateCopy)
	reportedSources := make(map[string]struct{}, len(reviewed.Items))
	var sameCount, safeCount int
	for _, item := range reviewed.Items {
		if !filepath.IsAbs(item.SourcePath) {
			return transferConflictApplySummary{}, fmt.Errorf("reviewed conflict report has a non-absolute source path %q", item.SourcePath)
		}
		item.SourcePath = filepath.Clean(item.SourcePath)
		if _, duplicate := reportedSources[item.SourcePath]; duplicate {
			return transferConflictApplySummary{}, fmt.Errorf("reviewed conflict report repeats source path %q", item.SourcePath)
		}
		reportedSources[item.SourcePath] = struct{}{}
		if item.SamePageSequence {
			sameCount++
		}
		if !item.SafeDuplicateCopy {
			continue
		}
		if !item.SourceStatMatchesPlan || !item.SourceHashMatchesPlan || !item.SamePageSequence || item.SourcePageCount < 1 || item.SourcePageCount != item.TargetPageCount || item.SourceArchiveSHA256 == "" || item.SourcePageSequenceSHA256 == "" || item.SourcePageSequenceSHA256 != item.TargetPageSequenceSHA256 {
			return transferConflictApplySummary{}, fmt.Errorf("reviewed report contains an unverified duplicate source %q", item.SourcePath)
		}
		if !filepath.IsAbs(item.TargetPath) || filepath.Clean(item.TargetDownloadPath) != filepath.Clean(item.TargetPath) || item.TargetRecordedPageCount != item.TargetPageCount {
			return transferConflictApplySummary{}, fmt.Errorf("reviewed report has an invalid exact database target for %q", item.SourcePath)
		}
		item.TargetPath = filepath.Clean(item.TargetPath)
		selected[item.SourcePath] = item
		safeCount++
	}
	if sameCount != reviewed.SamePageSequence || safeCount != reviewed.SafeDuplicateCopy {
		return transferConflictApplySummary{}, errors.New("reviewed conflict report summary does not match its item list")
	}
	if reportPath == planPath {
		return transferConflictApplySummary{}, errors.New("reviewed conflict report cannot be the transfer plan")
	}

	planDB, err := sql.Open("sqlite", planPath)
	if err != nil {
		return transferConflictApplySummary{}, fmt.Errorf("open transfer plan: %w", err)
	}
	planDB.SetMaxOpenConns(1)
	defer planDB.Close()
	var version int
	if err := planDB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return transferConflictApplySummary{}, fmt.Errorf("read transfer plan schema version: %w", err)
	}
	if version != 5 {
		return transferConflictApplySummary{}, fmt.Errorf("transfer plan schema version is %d; duplicate cleanup requires version 5", version)
	}
	summary := transferConflictApplySummary{Plan: planPath, Report: reportPath, Selected: safeCount, Preserved: len(reviewed.Items) - safeCount}
	var sourceRoot, targetRoot string
	if err := planDB.QueryRowContext(ctx, `SELECT database_path,source_root,target_root FROM plan_meta WHERE id=1`).Scan(&summary.Database, &sourceRoot, &targetRoot); err != nil {
		return transferConflictApplySummary{}, fmt.Errorf("read transfer plan metadata: %w", err)
	}
	for label, path := range map[string]*string{"database": &summary.Database, "source root": &sourceRoot, "target root": &targetRoot} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return transferConflictApplySummary{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	if filepath.Clean(reviewed.Database) != summary.Database {
		return transferConflictApplySummary{}, errors.New("reviewed conflict report belongs to a different library database")
	}
	library, err := openReadOnly(summary.Database)
	if err != nil {
		return transferConflictApplySummary{}, fmt.Errorf("open live library read-only: %w", err)
	}
	defer library.Close()

	type planConflictState struct {
		sourcePath, targetPath, connector, mangaID, chapterID, title, titleKey string
		status, applyStatus, applyError, contentHash                           string
		sizeBytes, modifiedNS                                                  int64
		pageCount                                                              int
	}
	states := make(map[string]planConflictState, len(selected))
	for _, item := range selected {
		if !pathWithinRoot(item.SourcePath, sourceRoot) || !pathWithinRoot(item.TargetPath, targetRoot) {
			return transferConflictApplySummary{}, fmt.Errorf("reviewed duplicate path escapes its planned root: %q", item.SourcePath)
		}
		var state planConflictState
		if err := planDB.QueryRowContext(ctx, `SELECT source_path,target_path,connector,manga_id,chapter_id,title,title_key,status,apply_status,apply_error,content_hash,size_bytes,modified_ns,page_count FROM transfer_items WHERE source_path=?`, item.SourcePath).Scan(&state.sourcePath, &state.targetPath, &state.connector, &state.mangaID, &state.chapterID, &state.title, &state.titleKey, &state.status, &state.applyStatus, &state.applyError, &state.contentHash, &state.sizeBytes, &state.modifiedNS, &state.pageCount); err != nil {
			return transferConflictApplySummary{}, fmt.Errorf("read reviewed transfer row for %q: %w", item.SourcePath, err)
		}
		contentHashMatches := state.contentHash == item.SourceArchiveSHA256 && (item.SourceHashWasRecorded || (state.status == "blocked-target-exists" && state.applyStatus == "applied" && state.applyError == conflictApplyCompletedNote))
		if state.status == "blocked-target-exists" && state.applyStatus == "pending" && state.contentHash == "" && !item.SourceHashWasRecorded {
			contentHashMatches = true
		}
		if filepath.Clean(state.sourcePath) != item.SourcePath || filepath.Clean(state.targetPath) != item.TargetPath || state.connector != item.Connector || state.mangaID != item.MangaID || state.chapterID != item.ChapterID || state.title != item.Title || state.titleKey != item.TitleKey || state.status != item.PlanStatus || (state.status != "ready" && state.status != "blocked-target-exists") || state.pageCount != item.SourcePageCount || !contentHashMatches {
			return transferConflictApplySummary{}, fmt.Errorf("reviewed identity or source hash no longer matches transfer plan for %q", item.SourcePath)
		}
		switch {
		case state.applyStatus == "blocked" && state.status == "ready" && state.applyError == conflictApplyBlockedReason:
		case state.applyStatus == "pending" && state.status == "blocked-target-exists" && state.applyError == "":
		case state.applyStatus == "applied":
			if state.applyError != conflictApplyCompletedNote {
				return transferConflictApplySummary{}, fmt.Errorf("transfer row %q was applied by a different operation", item.SourcePath)
			}
		default:
			return transferConflictApplySummary{}, fmt.Errorf("transfer row %q has unexpected plan/apply state %q/%q", item.SourcePath, state.status, state.applyStatus)
		}
		states[item.SourcePath] = state
	}
	blockedRows, err := planDB.QueryContext(ctx, `SELECT source_path FROM transfer_items WHERE (status='ready' AND apply_status='blocked' AND apply_error=?) OR (status='blocked-target-exists' AND apply_status='pending') ORDER BY source_path`, conflictApplyBlockedReason)
	if err != nil {
		return transferConflictApplySummary{}, fmt.Errorf("check conflict report coverage: %w", err)
	}
	for blockedRows.Next() {
		var sourcePath string
		if err := blockedRows.Scan(&sourcePath); err != nil {
			_ = blockedRows.Close()
			return transferConflictApplySummary{}, fmt.Errorf("scan remaining conflict path: %w", err)
		}
		if _, ok := reportedSources[filepath.Clean(sourcePath)]; !ok {
			_ = blockedRows.Close()
			return transferConflictApplySummary{}, fmt.Errorf("reviewed report does not include current conflict %q", sourcePath)
		}
	}
	if err := blockedRows.Err(); err != nil {
		_ = blockedRows.Close()
		return transferConflictApplySummary{}, fmt.Errorf("read current conflict paths: %w", err)
	}
	if err := blockedRows.Close(); err != nil {
		return transferConflictApplySummary{}, err
	}

	for _, item := range reviewed.Items {
		outcome := transferConflictApplyOutcome{SourcePath: item.SourcePath, TargetPath: item.TargetPath}
		if !item.SafeDuplicateCopy {
			outcome.Status = "preserved"
			outcome.Reason = item.Reason
			summary.Items = append(summary.Items, outcome)
			continue
		}
		state := states[item.SourcePath]
		if err := validateReviewedConflictTarget(ctx, library, targetRoot, item); err != nil {
			outcome.Status = "preserved"
			outcome.Reason = err.Error()
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		sourceExists, err := validateReviewedConflictSource(sourceRoot, item, state.sizeBytes, state.modifiedNS)
		if err != nil {
			outcome.Status = "preserved"
			outcome.Reason = err.Error()
			summary.Failed++
			summary.Items = append(summary.Items, outcome)
			continue
		}
		if state.applyStatus == "applied" {
			if sourceExists {
				outcome.Status = "preserved"
				outcome.Reason = "source exists after the transfer plan recorded duplicate cleanup; preserving it"
				summary.Failed++
			} else {
				outcome.Status = "already-applied"
				outcome.Reason = "reviewed duplicate cleanup is already recorded in the transfer plan"
				summary.AlreadyApplied++
			}
			summary.Items = append(summary.Items, outcome)
			continue
		}
		if sourceExists {
			if err := removeVerifiedSource(item.SourcePath, item.SourceArchiveSHA256, state.sizeBytes, state.modifiedNS); err != nil {
				outcome.Status = "preserved"
				outcome.Reason = err.Error()
				summary.Failed++
				summary.Items = append(summary.Items, outcome)
				continue
			}
			if err := updateTransferApplyState(ctx, planDB, item.SourcePath, "applied", conflictApplyCompletedNote, item.SourceArchiveSHA256, "", true); err != nil {
				outcome.Status = "removed-uncheckpointed"
				outcome.Reason = fmt.Sprintf("source removed after exact verification but transfer plan checkpoint failed: %v", err)
				summary.Failed++
				summary.Items = append(summary.Items, outcome)
				continue
			}
			outcome.Status = "removed"
			outcome.Reason = "ordered pages and exact canonical database target were reverified before source removal"
			summary.Removed++
		} else {
			if err := updateTransferApplyState(ctx, planDB, item.SourcePath, "applied", conflictApplyCompletedNote, item.SourceArchiveSHA256, "", true); err != nil {
				outcome.Status = "absent-uncheckpointed"
				outcome.Reason = fmt.Sprintf("source was already absent but transfer plan checkpoint failed: %v", err)
				summary.Failed++
				summary.Items = append(summary.Items, outcome)
				continue
			}
			outcome.Status = "already-absent"
			outcome.Reason = "source was already absent; exact canonical target and database row verified"
			summary.AlreadyAbsent++
		}
		summary.Items = append(summary.Items, outcome)
	}
	return summary, nil
}

func validateReviewedConflictTarget(ctx context.Context, library *sql.DB, targetRoot string, item transferConflictPageItem) error {
	if !pathWithinRoot(item.TargetPath, targetRoot) {
		return errors.New("canonical target escapes its planned root")
	}
	targetInfo, err := os.Lstat(item.TargetPath)
	if err != nil {
		return fmt.Errorf("inspect canonical target: %w", err)
	}
	if !targetInfo.Mode().IsRegular() || targetInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("canonical target is not a regular non-symlink file")
	}
	if !resolvedPathWithinRoot(item.TargetPath, targetRoot) {
		return errors.New("canonical target resolves outside its planned root")
	}
	digest, pageCount, err := archivePageSequenceDigest(item.TargetPath)
	if err != nil {
		return fmt.Errorf("read canonical target pages: %w", err)
	}
	if pageCount != item.TargetPageCount || digest != item.TargetPageSequenceSHA256 {
		return errors.New("canonical target page sequence changed since comparison")
	}
	recordedTitleKey := item.TargetRecordedTitleKey
	if recordedTitleKey == "" {
		recordedTitleKey = item.TitleKey
	}
	var recordedPath string
	var recordedPageCount int
	if err := library.QueryRowContext(ctx, `SELECT download_path,page_count FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, item.Connector, item.MangaID, recordedTitleKey).Scan(&recordedPath, &recordedPageCount); err != nil {
		return fmt.Errorf("read exact canonical download row: %w", err)
	}
	if filepath.Clean(recordedPath) != filepath.Clean(item.TargetPath) || recordedPageCount != item.TargetPageCount {
		return errors.New("live database no longer points to the exact canonical target and page count")
	}
	return nil
}

func validateReviewedConflictSource(sourceRoot string, item transferConflictPageItem, plannedSize, plannedModifiedNS int64) (bool, error) {
	if !pathWithinRoot(item.SourcePath, sourceRoot) {
		return false, errors.New("legacy source escapes its planned root")
	}
	info, err := os.Lstat(item.SourcePath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect legacy source: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("legacy source is not a regular non-symlink file")
	}
	if !resolvedPathWithinRoot(item.SourcePath, sourceRoot) {
		return false, errors.New("legacy source resolves outside its planned root")
	}
	if info.Size() != plannedSize || info.ModTime().UnixNano() != plannedModifiedNS {
		return false, errors.New("legacy source size or modification time changed since transfer plan")
	}
	hash, err := hashArchive(item.SourcePath)
	if err != nil {
		return false, fmt.Errorf("hash legacy source: %w", err)
	}
	if hash != item.SourceArchiveSHA256 {
		return false, errors.New("legacy source archive hash changed since comparison")
	}
	digest, pageCount, err := archivePageSequenceDigest(item.SourcePath)
	if err != nil {
		return false, fmt.Errorf("read legacy source pages: %w", err)
	}
	if pageCount != item.SourcePageCount || digest != item.SourcePageSequenceSHA256 {
		return false, errors.New("legacy source page sequence changed since comparison")
	}
	return true, nil
}

func resolvedPathWithinRoot(path, root string) bool {
	resolvedRoot, rootErr := filepath.EvalSymlinks(root)
	resolvedPath, pathErr := filepath.EvalSymlinks(path)
	return rootErr == nil && pathErr == nil && pathWithinRoot(resolvedPath, resolvedRoot)
}

func applyTransferPlan(ctx context.Context, databasePath, planPath, targetRoot string, limit int) (transferApplySummary, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(planPath) == "" || strings.TrimSpace(targetRoot) == "" {
		return transferApplySummary{}, errors.New("database, transfer plan, and target root are required to apply a plan")
	}
	if limit < 0 {
		return transferApplySummary{}, errors.New("apply limit cannot be negative")
	}
	var err error
	for label, path := range map[string]*string{"database": &databasePath, "plan": &planPath, "target root": &targetRoot} {
		*path, err = filepath.Abs(*path)
		if err != nil {
			return transferApplySummary{}, fmt.Errorf("resolve %s path: %w", label, err)
		}
	}
	if databasePath == planPath {
		return transferApplySummary{}, errors.New("transfer plan cannot be the library database")
	}

	planDB, err := sql.Open("sqlite", planPath)
	if err != nil {
		return transferApplySummary{}, fmt.Errorf("open transfer plan: %w", err)
	}
	planDB.SetMaxOpenConns(1)
	defer planDB.Close()
	var version int
	if err := planDB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return transferApplySummary{}, fmt.Errorf("read transfer plan version: %w", err)
	}
	if version != 5 {
		return transferApplySummary{}, fmt.Errorf("transfer plan schema version is %d; apply requires version 5; create a fresh plan", version)
	}
	var planDatabase, sourceRoot, plannedTarget string
	if err := planDB.QueryRowContext(ctx, `SELECT database_path,source_root,target_root FROM plan_meta WHERE id=1`).Scan(&planDatabase, &sourceRoot, &plannedTarget); err != nil {
		return transferApplySummary{}, fmt.Errorf("read transfer plan metadata: %w", err)
	}
	planDatabase, err = filepath.Abs(planDatabase)
	if err != nil {
		return transferApplySummary{}, fmt.Errorf("resolve database recorded in transfer plan: %w", err)
	}
	plannedTarget, err = filepath.Abs(plannedTarget)
	if err != nil {
		return transferApplySummary{}, fmt.Errorf("resolve target recorded in transfer plan: %w", err)
	}
	sourceRoot, err = filepath.Abs(sourceRoot)
	if err != nil {
		return transferApplySummary{}, fmt.Errorf("resolve source root recorded in transfer plan: %w", err)
	}
	if planDatabase != databasePath {
		return transferApplySummary{}, fmt.Errorf("transfer plan references library %q, not %q", planDatabase, databasePath)
	}
	if plannedTarget != targetRoot {
		return transferApplySummary{}, fmt.Errorf("transfer plan targets %q, not %q", plannedTarget, targetRoot)
	}
	if pathWithinRoot(planPath, sourceRoot) || pathWithinRoot(planPath, targetRoot) {
		return transferApplySummary{}, errors.New("transfer plan must remain outside both archive roots")
	}
	if info, err := os.Lstat(targetRoot); err != nil {
		return transferApplySummary{}, fmt.Errorf("inspect canonical target root: %w", err)
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return transferApplySummary{}, errors.New("canonical target root is not a real directory")
	}

	store, err := model.Open(databasePath)
	if err != nil {
		return transferApplySummary{}, fmt.Errorf("open library for archive import: %w", err)
	}
	defer store.Close()

	rows, err := planDB.QueryContext(ctx, `SELECT source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,status,reason,size_bytes,modified_ns,page_count,apply_status,apply_error,content_hash,temp_path,applied_at FROM transfer_items WHERE status='ready' ORDER BY source_path`)
	if err != nil {
		return transferApplySummary{}, fmt.Errorf("read ready transfer plan items: %w", err)
	}
	items := make([]plannedApplyItem, 0)
	for rows.Next() {
		var item plannedApplyItem
		if err := rows.Scan(&item.sourcePath, &item.targetPath, &item.connector, &item.mangaID, &item.chapterID, &item.title, &item.titleKey, &item.chapterTitle, &item.language, &item.status, &item.reason, &item.sizeBytes, &item.modifiedNS, &item.pageCount, &item.applyStatus, &item.applyError, &item.contentHash, &item.tempPath, &item.appliedAt); err != nil {
			_ = rows.Close()
			return transferApplySummary{}, fmt.Errorf("scan ready transfer plan item: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return transferApplySummary{}, fmt.Errorf("read ready transfer plan items: %w", err)
	}
	if err := rows.Close(); err != nil {
		return transferApplySummary{}, err
	}

	started := time.Now()
	summary := transferApplySummary{Plan: planPath, Database: databasePath, TargetRoot: targetRoot, Ready: len(items)}
	for _, item := range items {
		if item.applyStatus == "applied" || item.applyStatus == "blocked" {
			continue
		}
		if limit > 0 && summary.Attempted >= limit {
			break
		}
		summary.Attempted++
		state, contentHash, tempPath, applyErr := applyOneTransferItem(ctx, planDB, store, item, sourceRoot, targetRoot)
		if updateErr := updateTransferApplyState(ctx, planDB, item.sourcePath, state, applyErrText(applyErr), contentHash, tempPath, state == "applied"); updateErr != nil {
			return summary, fmt.Errorf("save apply checkpoint for %q: %w", item.sourcePath, updateErr)
		}
		if applyErr != nil && state != "blocked" && state != "deferred" {
			fmt.Fprintf(os.Stderr, "archive transfer failed for %q: %v\n", item.sourcePath, applyErr)
		}
		if summary.Attempted%100 == 0 {
			fmt.Fprintf(os.Stderr, "archive transfer checkpoint: attempted=%d ready=%d elapsed=%s\n", summary.Attempted, summary.Ready, time.Since(started).Round(time.Second))
		}
	}
	if err := planDB.QueryRowContext(ctx, `SELECT count(*) FROM transfer_items WHERE status='ready' AND apply_status='applied'`).Scan(&summary.Applied); err != nil {
		return summary, fmt.Errorf("count applied transfer items: %w", err)
	}
	if err := planDB.QueryRowContext(ctx, `SELECT count(*) FROM transfer_items WHERE status='ready' AND apply_status='blocked'`).Scan(&summary.Blocked); err != nil {
		return summary, fmt.Errorf("count blocked transfer items: %w", err)
	}
	summary.Pending = summary.Ready - summary.Applied - summary.Blocked
	summary.ElapsedMS = time.Since(started).Milliseconds()
	return summary, nil
}

func applyOneTransferItem(ctx context.Context, planDB *sql.DB, store *model.Store, item plannedApplyItem, sourceRoot, targetRoot string) (state, contentHash, tempPath string, err error) {
	state, contentHash, tempPath = item.applyStatus, item.contentHash, item.tempPath
	if item.applyStatus == "" {
		state = "pending"
	}
	if !pathWithinRoot(item.sourcePath, sourceRoot) || !pathWithinRoot(item.targetPath, targetRoot) || filepath.Clean(item.sourcePath) == filepath.Clean(item.targetPath) {
		return "blocked", contentHash, "", errors.New("planned source or target escapes its reviewed root")
	}
	_, err = store.GetBookmark(ctx, item.connector, item.mangaID)
	if err != nil {
		return "blocked", contentHash, "", fmt.Errorf("source bookmark is no longer active; keeping the legacy archive: %w", err)
	}
	canonical, err := store.CanonicalTitleForSource(ctx, item.connector, item.mangaID)
	if err != nil {
		return "blocked", contentHash, "", fmt.Errorf("resolve current canonical title: %w", err)
	}
	plannedCanonicalPath, err := canonicalArchiveTarget(targetRoot, canonical.DirectoryName, item.connector, item.mangaID, item.language, item.chapterTitle, filepath.Ext(item.targetPath))
	if err != nil || filepath.Clean(plannedCanonicalPath) != filepath.Clean(item.targetPath) {
		return "blocked", contentHash, "", errors.New("current canonical title path differs from the reviewed target")
	}
	if state, _, found, err := store.ChapterState(ctx, item.connector, item.mangaID, item.chapterID, item.language); err != nil {
		return "failed", contentHash, tempPath, fmt.Errorf("inspect current chapter state: %w", err)
	} else if found && state == "downloading" {
		return "deferred", contentHash, tempPath, errors.New("chapter is actively downloading; source archive kept for a later pass")
	}
	if err := ensureSafeTargetDirectory(targetRoot, item.targetPath); err != nil {
		return "blocked", contentHash, tempPath, err
	}

	sourceInfo, sourceErr := os.Lstat(item.sourcePath)
	if sourceErr != nil && !errors.Is(sourceErr, os.ErrNotExist) {
		return "failed", contentHash, tempPath, fmt.Errorf("inspect legacy source archive: %w", sourceErr)
	}
	targetInfo, targetErr := os.Lstat(item.targetPath)
	if targetErr != nil && !errors.Is(targetErr, os.ErrNotExist) {
		return "failed", contentHash, tempPath, fmt.Errorf("inspect canonical target archive: %w", targetErr)
	}
	if targetErr == nil && (!targetInfo.Mode().IsRegular() || targetInfo.Mode()&os.ModeSymlink != 0) {
		return "blocked", contentHash, tempPath, errors.New("canonical target exists but is not a regular file")
	}
	if sourceErr != nil {
		if state != "database-recorded" && state != "applied" {
			return "blocked", contentHash, tempPath, errors.New("legacy source is missing before a completed database checkpoint; archive kept unverified")
		}
		if targetErr != nil || contentHash == "" {
			return "blocked", contentHash, tempPath, errors.New("source is missing and the verified target hash is unavailable")
		}
		targetHash, hashErr := hashArchive(item.targetPath)
		if hashErr != nil || targetHash != contentHash {
			return "blocked", contentHash, tempPath, errors.New("source is missing and canonical target does not match its saved hash")
		}
		if err := verifyImportedArchive(ctx, store, item); err != nil {
			return "failed", contentHash, tempPath, err
		}
		return "applied", contentHash, "", nil
	}
	if !sourceInfo.Mode().IsRegular() || sourceInfo.Mode()&os.ModeSymlink != 0 || sourceInfo.Size() != item.sizeBytes || sourceInfo.ModTime().UnixNano() != item.modifiedNS {
		return "blocked", contentHash, tempPath, errors.New("legacy source type, size, or modification time differs from the reviewed plan")
	}
	sourceHash, err := hashArchive(item.sourcePath)
	if err != nil {
		return "failed", contentHash, tempPath, fmt.Errorf("hash legacy source archive: %w", err)
	}
	if contentHash != "" && sourceHash != contentHash {
		return "blocked", contentHash, tempPath, errors.New("legacy source hash differs from the saved transfer checkpoint")
	}
	contentHash = sourceHash
	if targetErr == nil {
		targetHash, err := hashArchive(item.targetPath)
		if err != nil {
			return "failed", contentHash, tempPath, fmt.Errorf("hash existing canonical target: %w", err)
		}
		if targetHash != contentHash {
			return "blocked", contentHash, tempPath, errors.New("canonical target already exists with different contents; legacy source preserved")
		}
		pageCount, err := domain.CountCBZPages(item.targetPath)
		if err != nil || pageCount != item.pageCount {
			return "blocked", contentHash, tempPath, errors.New("identical target archive failed the reviewed page-count check")
		}
		if item.applyStatus == "copying" && item.tempPath == transferTempPath(item.sourcePath, item.targetPath) {
			if tempInfo, tempErr := os.Lstat(item.tempPath); tempErr == nil && os.SameFile(targetInfo, tempInfo) {
				if err := os.Remove(item.tempPath); err != nil {
					return "failed", contentHash, item.tempPath, fmt.Errorf("remove recovered transfer temp link: %w", err)
				}
			}
		}
		state = "target-copied"
	} else {
		tempPath = transferTempPath(item.sourcePath, item.targetPath)
		if item.applyStatus == "copying" {
			if item.tempPath != tempPath {
				return "blocked", contentHash, item.tempPath, errors.New("recorded transfer temp path differs from the deterministic plan path")
			}
			recovered, recoverErr := recoverTransferTemp(item.tempPath, item.targetPath, item.pageCount, contentHash)
			if recoverErr != nil {
				return "failed", contentHash, item.tempPath, recoverErr
			}
			if recovered {
				state = "target-copied"
				tempPath = ""
				if err := updateTransferApplyState(ctx, planDB, item.sourcePath, state, "", contentHash, "", false); err != nil {
					return "failed", contentHash, "", fmt.Errorf("save recovered-copy checkpoint: %w", err)
				}
			} else {
				tempPath = transferTempPath(item.sourcePath, item.targetPath)
			}
		}
		if state != "target-copied" {
			if err := updateTransferApplyState(ctx, planDB, item.sourcePath, "copying", "", contentHash, tempPath, false); err != nil {
				return "failed", contentHash, tempPath, fmt.Errorf("save copy checkpoint: %w", err)
			}
			if err := copyArchiveNoReplace(item.sourcePath, tempPath, item.targetPath, item.sizeBytes, item.modifiedNS, item.pageCount, contentHash); err != nil {
				return "failed", contentHash, "", err
			}
			tempPath = ""
			state = "target-copied"
			if err := updateTransferApplyState(ctx, planDB, item.sourcePath, state, "", contentHash, tempPath, false); err != nil {
				return "failed", contentHash, tempPath, fmt.Errorf("save verified-copy checkpoint: %w", err)
			}
		}
	}

	archive := model.ExistingChapter{Connector: item.connector, MangaID: item.mangaID, TitleKey: item.titleKey, Title: item.chapterTitle, Path: item.targetPath, PageCount: item.pageCount}
	if err := importExistingArchiveWithRetry(ctx, store, archive, item.chapterID, item.language); err != nil {
		if errors.Is(err, model.ErrChapterDownloadActive) {
			return "deferred", contentHash, tempPath, err
		}
		if errors.Is(err, model.ErrExistingChapterPathConflict) {
			return "blocked", contentHash, tempPath, err
		}
		return "failed", contentHash, tempPath, fmt.Errorf("record verified archive in library: %w", err)
	}
	if err := verifyImportedArchive(ctx, store, item); err != nil {
		return "failed", contentHash, tempPath, err
	}
	if err := updateTransferApplyState(ctx, planDB, item.sourcePath, "database-recorded", "", contentHash, tempPath, false); err != nil {
		return "failed", contentHash, tempPath, fmt.Errorf("save database checkpoint: %w", err)
	}
	if err := removeVerifiedSource(item.sourcePath, contentHash, item.sizeBytes, item.modifiedNS); err != nil {
		return "database-recorded", contentHash, tempPath, err
	}
	return "applied", contentHash, "", nil
}

func importExistingArchiveWithRetry(ctx context.Context, store *model.Store, archive model.ExistingChapter, chapterID, language string) error {
	return retrySQLiteBusy(ctx, func() error {
		return store.ImportExistingArchive(ctx, archive, chapterID, language)
	})
}

func retrySQLiteBusy(ctx context.Context, operation func() error) error {
	var err error
	for attempt := 0; attempt < transferSQLiteBusyAttempts; attempt++ {
		if err = operation(); err == nil || !isSQLiteBusyError(err) || attempt+1 == transferSQLiteBusyAttempts {
			return err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 50 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
	return err
}

func isSQLiteBusyError(err error) bool {
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		return coded.Code()&0xff == 5
	}
	return strings.Contains(strings.ToUpper(err.Error()), "SQLITE_BUSY")
}

func verifyImportedArchive(ctx context.Context, store *model.Store, item plannedApplyItem) error {
	downloaded, err := store.GetDownloadedChapter(ctx, item.connector, item.mangaID, item.titleKey)
	if err != nil {
		return fmt.Errorf("verify imported download row: %w", err)
	}
	if filepath.Clean(downloaded.Path) != filepath.Clean(item.targetPath) || downloaded.PageCount != item.pageCount {
		return errors.New("download database row does not match the verified canonical archive")
	}
	state, path, found, err := store.ChapterState(ctx, item.connector, item.mangaID, item.chapterID, item.language)
	if err != nil {
		return fmt.Errorf("verify downloaded chapter state: %w", err)
	}
	if !found || state != "downloaded" || filepath.Clean(path) != filepath.Clean(item.targetPath) {
		return errors.New("chapter state does not point at the verified canonical archive")
	}
	return nil
}

// recoverTransferTemp resumes only the temp path persisted before a copy began.
// An incomplete regular temp is removed and copied again; unknown file types are
// left in place for review. A complete temp is published without replacement.
func recoverTransferTemp(temp, target string, pageCount int, expectedHash string) (bool, error) {
	info, err := os.Lstat(temp)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect recorded transfer temp %q: %w", temp, err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("recorded transfer temp %q is not a regular file; preserve it for review", temp)
	}
	hash, err := hashArchive(temp)
	if err != nil {
		return false, fmt.Errorf("hash recorded transfer temp %q: %w", temp, err)
	}
	if hash != expectedHash {
		if err := os.Remove(temp); err != nil {
			return false, fmt.Errorf("remove incomplete task-owned transfer temp %q: %w", temp, err)
		}
		return false, nil
	}
	pages, err := domain.CountCBZPages(temp)
	if err != nil || pages != pageCount {
		return false, fmt.Errorf("complete transfer temp page count is %d, want %d: %v; preserve it for review", pages, pageCount, err)
	}
	if err := os.Link(temp, target); err != nil {
		return false, fmt.Errorf("publish recovered transfer temp without replacing target: %w", err)
	}
	targetHash, err := hashArchive(target)
	if err != nil || targetHash != expectedHash {
		return false, errors.New("recovered canonical archive failed its SHA-256 verification")
	}
	if err := os.Remove(temp); err != nil {
		return false, fmt.Errorf("remove recovered transfer temp link %q: %w", temp, err)
	}
	return true, nil
}

func ensureSafeTargetDirectory(root, target string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return err
	}
	if !pathWithinRoot(target, root) {
		return errors.New("canonical target escapes the configured title root")
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("inspect target root: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("target root is not a real directory")
	}
	relativeDir, err := filepath.Rel(root, filepath.Dir(target))
	if err != nil {
		return err
	}
	current := root
	if relativeDir == "." {
		return nil
	}
	for _, part := range strings.Split(relativeDir, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(current, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("create canonical directory %q: %w", current, err)
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			return fmt.Errorf("inspect canonical directory %q: %w", current, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("canonical directory %q is not a real directory", current)
		}
	}
	return nil
}

func transferTempPath(source, target string) string {
	digest := sha256.Sum256([]byte(filepath.Clean(source) + "\x00" + filepath.Clean(target)))
	return filepath.Join(filepath.Dir(target), ".hakuneko-transfer-"+hex.EncodeToString(digest[:8])+".tmp")
}

func copyArchiveNoReplace(source, temp, target string, sizeBytes, modifiedNS int64, pageCount int, expectedHash string) error {
	if _, err := os.Lstat(temp); err == nil {
		return fmt.Errorf("transfer temp path already exists; preserve it for review: %q", temp)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect transfer temp path %q: %w", temp, err)
	}
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return fmt.Errorf("inspect source before copy: %w", err)
	}
	if !sourceInfo.Mode().IsRegular() || sourceInfo.Mode()&os.ModeSymlink != 0 || sourceInfo.Size() != sizeBytes || sourceInfo.ModTime().UnixNano() != modifiedNS {
		return errors.New("source changed before copy; preserve it and refresh the plan")
	}
	input, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open legacy source archive: %w", err)
	}
	defer input.Close()
	output, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create transfer temp archive: %w", err)
	}
	cleanupTemp := true
	defer func() {
		_ = output.Close()
		if cleanupTemp {
			_ = os.Remove(temp)
		}
	}()
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(output, hash), input)
	if err != nil {
		return fmt.Errorf("copy legacy archive to canonical directory: %w", err)
	}
	if written != sizeBytes || hex.EncodeToString(hash.Sum(nil)) != expectedHash {
		return errors.New("copied archive size or SHA-256 differs from the source")
	}
	if err := output.Sync(); err != nil {
		return fmt.Errorf("sync copied archive: %w", err)
	}
	if err := output.Close(); err != nil {
		return fmt.Errorf("close copied archive: %w", err)
	}
	after, err := os.Lstat(source)
	if err != nil {
		return fmt.Errorf("recheck legacy source after copy: %w", err)
	}
	if after.Size() != sizeBytes || after.ModTime().UnixNano() != modifiedNS {
		return errors.New("legacy source changed during copy")
	}
	pages, err := domain.CountCBZPages(temp)
	if err != nil || pages != pageCount {
		return fmt.Errorf("copied archive page count is %d, want %d: %v", pages, pageCount, err)
	}
	if err := os.Link(temp, target); err != nil {
		return fmt.Errorf("publish canonical archive without replacing an existing file: %w", err)
	}
	targetHash, err := hashArchive(target)
	if err != nil || targetHash != expectedHash {
		return errors.New("published canonical archive failed its SHA-256 verification")
	}
	if err := os.Remove(temp); err != nil {
		cleanupTemp = false
		return fmt.Errorf("remove verified transfer temp link %q: %w", temp, err)
	}
	cleanupTemp = false
	return nil
}

func hashArchive(path string) (string, error) {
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

func removeVerifiedSource(source, expectedHash string, expectedSize, expectedModifiedNS int64) error {
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect legacy source before removal: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() != expectedSize || info.ModTime().UnixNano() != expectedModifiedNS {
		return errors.New("legacy source changed after database import; keeping it")
	}
	hash, err := hashArchive(source)
	if err != nil {
		return fmt.Errorf("verify legacy source before removal: %w", err)
	}
	if hash != expectedHash {
		return errors.New("legacy source hash changed after database import; keeping it")
	}
	if err := os.Remove(source); err != nil {
		return fmt.Errorf("remove verified legacy source: %w", err)
	}
	return nil
}

func updateTransferApplyState(ctx context.Context, planDB *sql.DB, sourcePath, state, failure, contentHash, tempPath string, applied bool) error {
	var appliedAt int64
	if applied {
		appliedAt = time.Now().UTC().Unix()
	}
	_, err := planDB.ExecContext(ctx, `UPDATE transfer_items SET apply_status=?,apply_error=?,content_hash=?,temp_path=?,applied_at=? WHERE source_path=?`, state, failure, contentHash, tempPath, appliedAt, sourcePath)
	return err
}

func applyErrText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func loadArchives(ctx context.Context, manifest *sql.DB) ([]archiveRecord, error) {
	rows, err := manifest.QueryContext(ctx, `SELECT source_path,connector,manga_id,title,status,title_id,directory_name,extension,size_bytes,modified_ns FROM archives ORDER BY source_path`)
	if err != nil {
		return nil, fmt.Errorf("read audited archives: %w", err)
	}
	defer rows.Close()
	var result []archiveRecord
	for rows.Next() {
		var item archiveRecord
		if err := rows.Scan(&item.path, &item.connector, &item.mangaID, &item.title, &item.status, &item.titleID, &item.directoryName, &item.extension, &item.sizeBytes, &item.modifiedNS); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func loadChapterIndex(ctx context.Context, db queryer) (map[sourceIdentity]map[string][]chapterRecord, map[sourceIdentity]map[string][]chapterRecord, error) {
	byTitle := make(map[sourceIdentity]map[string][]chapterRecord)
	byNumber := make(map[sourceIdentity]map[string][]chapterRecord)
	rows, err := db.QueryContext(ctx, `SELECT connector,manga_id,chapter_id,title,language FROM chapters
UNION
SELECT connector,manga_id,chapter_id,title,language FROM chapter_cache
ORDER BY connector,manga_id,chapter_id,language`)
	if err != nil {
		return nil, nil, fmt.Errorf("read cached chapter records: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var identity sourceIdentity
		var item chapterRecord
		if err := rows.Scan(&identity.connector, &identity.mangaID, &item.id, &item.title, &item.language); err != nil {
			return nil, nil, err
		}
		normalized := domain.NormalizeChapterTitle(item.title)
		if normalized == "" {
			continue
		}
		if byTitle[identity] == nil {
			byTitle[identity] = make(map[string][]chapterRecord)
		}
		byTitle[identity][normalized] = append(byTitle[identity][normalized], item)
		if number := domain.CanonicalChapterNumber(item.title); number != "" {
			if byNumber[identity] == nil {
				byNumber[identity] = make(map[string][]chapterRecord)
			}
			byNumber[identity][number] = append(byNumber[identity][number], item)
		}
	}
	return byTitle, byNumber, rows.Err()
}

func loadDownloadedIndex(ctx context.Context, db queryer) (map[sourceIdentity]map[string]struct{}, error) {
	result := make(map[sourceIdentity]map[string]struct{})
	rows, err := db.QueryContext(ctx, `SELECT connector,manga_id,title_key FROM downloaded_chapters ORDER BY connector,manga_id,title_key`)
	if err != nil {
		return nil, fmt.Errorf("read recorded downloaded chapters: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var identity sourceIdentity
		var key string
		if err := rows.Scan(&identity.connector, &identity.mangaID, &key); err != nil {
			return nil, err
		}
		if result[identity] == nil {
			result[identity] = make(map[string]struct{})
		}
		result[identity][key] = struct{}{}
	}
	return result, rows.Err()
}

func exactChapterCandidates(index map[sourceIdentity]map[string][]chapterRecord, identity sourceIdentity, label string) []chapterRecord {
	return index[identity][domain.NormalizeChapterTitle(label)]
}

func ordinalChapterCandidates(index map[sourceIdentity]map[string][]chapterRecord, identity sourceIdentity, label string) []chapterRecord {
	number := domain.CanonicalChapterNumber(label)
	if number == "" {
		return nil
	}
	var result []chapterRecord
	for _, candidate := range index[identity][number] {
		if domain.SameCanonicalChapterTitle(label, candidate.title) {
			result = append(result, candidate)
		}
	}
	return result
}

func uniqueChapterRecords(items []chapterRecord) []chapterRecord {
	seen := make(map[string]struct{}, len(items))
	result := make([]chapterRecord, 0, len(items))
	for _, item := range items {
		key := item.id + "\x00" + item.language
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, item)
	}
	return result
}

func archiveLanguage(label string) string {
	lower := strings.ToLower(label)
	if strings.Contains(lower, "(id)") || strings.Contains(lower, "(indonesian)") {
		return "id"
	}
	if strings.Contains(lower, "(en)") || strings.Contains(lower, "(english)") {
		return "en"
	}
	return ""
}

func candidatesForLanguage(items []chapterRecord, language string) []chapterRecord {
	result := make([]chapterRecord, 0, len(items))
	for _, item := range items {
		if strings.EqualFold(item.language, language) {
			result = append(result, item)
		}
	}
	return result
}

func normalizedArchiveExtension(extension string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(extension)) {
	case ".cbz", ".zip":
		return ".cbz", true
	case ".cbr", ".rar":
		return ".cbr", true
	default:
		return "", false
	}
}

func canonicalArchiveTarget(root, titleDirectory, connector, mangaID, language, chapterTitle, inputExtension string) (string, error) {
	extension, ok := normalizedArchiveExtension(inputExtension)
	if !ok {
		return "", fmt.Errorf("unsupported archive extension %q", inputExtension)
	}
	name, err := domain.ChapterArchiveFilename(chapterTitle, extension)
	if err != nil {
		return "", err
	}
	return filepath.Join(domain.CanonicalTitleSourceDirectory(root, titleDirectory, connector, mangaID, language), name), nil
}

func safeArchivePath(root, relative string) (string, bool) {
	if filepath.IsAbs(relative) {
		return "", false
	}
	joined := filepath.Join(root, filepath.FromSlash(relative))
	absolute, err := filepath.Abs(joined)
	if err != nil || !pathWithinRoot(absolute, root) {
		return "", false
	}
	return absolute, true
}

func pathWithinRoot(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func duplicateTargets(items []transferItem) map[string]bool {
	counts := make(map[string]int)
	for _, item := range items {
		if item.status == "ready" {
			counts[item.targetPath]++
		}
	}
	duplicates := make(map[string]bool)
	for target, count := range counts {
		if count > 1 {
			duplicates[target] = true
		}
	}
	return duplicates
}

func writePlan(ctx context.Context, path string, summary planSummary, items []transferItem) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create transfer plan directory: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".legacy-archive-transfer-*.sqlite")
	if err != nil {
		return fmt.Errorf("create temporary transfer plan: %w", err)
	}
	temporary := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	defer func() {
		for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
			_ = os.Remove(temporary + suffix)
		}
	}()

	planDB, err := sql.Open("sqlite", temporary)
	if err != nil {
		return fmt.Errorf("open temporary transfer plan: %w", err)
	}
	planDB.SetMaxOpenConns(1)
	defer func() {
		if closeErr := planDB.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()
	if _, err := planDB.ExecContext(ctx, `PRAGMA journal_mode=DELETE;
		CREATE TABLE plan_meta(id INTEGER PRIMARY KEY CHECK(id=1),database_path TEXT NOT NULL,audit_manifest TEXT NOT NULL,source_root TEXT NOT NULL,target_root TEXT NOT NULL,created_at INTEGER NOT NULL,archives INTEGER NOT NULL,matched INTEGER NOT NULL,ready INTEGER NOT NULL,already_tracked INTEGER NOT NULL,no_chapter INTEGER NOT NULL,ambiguous INTEGER NOT NULL,status_counts_json TEXT NOT NULL);
		CREATE TABLE transfer_items(source_path TEXT PRIMARY KEY,target_path TEXT NOT NULL,connector TEXT NOT NULL,manga_id TEXT NOT NULL,chapter_id TEXT NOT NULL,title TEXT NOT NULL,title_key TEXT NOT NULL,chapter_title TEXT NOT NULL,language TEXT NOT NULL,status TEXT NOT NULL,reason TEXT NOT NULL,size_bytes INTEGER NOT NULL,modified_ns INTEGER NOT NULL,page_count INTEGER NOT NULL,apply_status TEXT NOT NULL DEFAULT 'pending',apply_error TEXT NOT NULL DEFAULT '',content_hash TEXT NOT NULL DEFAULT '',temp_path TEXT NOT NULL DEFAULT '',applied_at INTEGER NOT NULL DEFAULT 0);
		PRAGMA user_version=5;`); err != nil {
		return fmt.Errorf("create transfer plan schema: %w", err)
	}
	counts, err := json.Marshal(summary.StatusCounts)
	if err != nil {
		return err
	}
	if _, err := planDB.ExecContext(ctx, `INSERT INTO plan_meta(id,database_path,audit_manifest,source_root,target_root,created_at,archives,matched,ready,already_tracked,no_chapter,ambiguous,status_counts_json) VALUES(1,?,?,?,?,?,?,?,?,?,?,?,?)`, summary.Database, summary.AuditManifest, summary.SourceRoot, summary.TargetRoot, time.Now().UTC().Unix(), summary.Archives, summary.Matched, summary.Ready, summary.AlreadyTracked, summary.NoChapter, summary.Ambiguous, string(counts)); err != nil {
		return fmt.Errorf("write transfer plan metadata: %w", err)
	}
	tx, err := planDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transfer plan item transaction: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO transfer_items(source_path,target_path,connector,manga_id,chapter_id,title,title_key,chapter_title,language,status,reason,size_bytes,modified_ns,page_count) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, item := range items {
		if _, err := stmt.ExecContext(ctx, item.sourcePath, item.targetPath, item.connector, item.mangaID, item.chapterID, item.title, item.titleKey, item.chapterTitle, item.language, item.status, item.reason, item.sizeBytes, item.modifiedNS, item.pageCount); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return fmt.Errorf("write planned archive %q: %w", item.sourcePath, err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transfer plan: %w", err)
	}
	if err := planDB.Close(); err != nil {
		return err
	}
	if err := os.Link(temporary, path); err != nil {
		return fmt.Errorf("publish transfer plan without overwriting an existing plan: %w", err)
	}
	if err := os.Remove(temporary); err != nil {
		return fmt.Errorf("remove temporary plan link %q: %w", temporary, err)
	}
	return nil
}

func openReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String() + "?mode=ro"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
