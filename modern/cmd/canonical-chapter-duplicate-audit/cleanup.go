package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
)

const duplicateCleanupPlanVersion = 1

type duplicateCleanupPlan struct {
	Version      int                         `json:"version"`
	GeneratedAt  time.Time                   `json:"generatedAt"`
	Database     string                      `json:"database"`
	DownloadRoot string                      `json:"downloadRoot"`
	SourceReport string                      `json:"sourceReport"`
	Summary      duplicateCleanupPlanSummary `json:"summary"`
	Items        []duplicateCleanupItem      `json:"items"`
}

type duplicateCleanupPlanSummary struct {
	ExactPairsWithoutPrimary int   `json:"exactPairsWithoutPrimary"`
	ReadyFiles               int   `json:"readyFiles"`
	BlockedFiles             int   `json:"blockedFiles"`
	DownloadRows             int   `json:"downloadRows"`
	ChapterRows              int   `json:"chapterRows"`
	PotentialBytes           int64 `json:"potentialBytes"`
}

type duplicateCleanupItem struct {
	Status          string                 `json:"status"`
	Reason          string                 `json:"reason,omitempty"`
	TitleID         string                 `json:"titleId"`
	Title           string                 `json:"title"`
	ChapterIdentity string                 `json:"chapterIdentity"`
	ChapterTitle    string                 `json:"chapterTitle"`
	Language        string                 `json:"language"`
	PageCount       int                    `json:"pageCount"`
	PageDigest      string                 `json:"pageSequenceSha256"`
	Keeper          duplicateFileSnapshot  `json:"keeper"`
	Duplicate       duplicateFileSnapshot  `json:"duplicate"`
	DownloadRows    []downloadPathSnapshot `json:"downloadRows"`
	ChapterRows     []chapterPathSnapshot  `json:"chapterRows"`
}

type duplicateFileSnapshot struct {
	Connector       string `json:"connector"`
	MangaID         string `json:"mangaId"`
	TitleKey        string `json:"titleKey"`
	Title           string `json:"title"`
	Path            string `json:"path"`
	Bytes           int64  `json:"bytes"`
	ModTimeUnixNano int64  `json:"modTimeUnixNano"`
	PageCount       int    `json:"pageCount"`
	PageDigest      string `json:"pageSequenceSha256"`
}

type downloadPathSnapshot struct {
	Connector     string `json:"connector"`
	MangaID       string `json:"mangaId"`
	TitleKey      string `json:"titleKey"`
	Title         string `json:"title"`
	Path          string `json:"path"`
	PageCount     int    `json:"pageCount"`
	FileSizeBytes int64  `json:"fileSizeBytes"`
}

type chapterPathSnapshot struct {
	Connector string `json:"connector"`
	MangaID   string `json:"mangaId"`
	ChapterID string `json:"chapterId"`
	Title     string `json:"title"`
	Language  string `json:"language"`
	State     string `json:"state"`
	Path      string `json:"path"`
}

type cleanupCandidate struct {
	titleID, title, chapterIdentity, language, digest string
	keeper, duplicate                                 archive
}

type cleanupApplySummary struct {
	PlannedFiles        int   `json:"plannedFiles"`
	DatabaseRowsUpdated int   `json:"databaseRowsUpdated"`
	ChapterRowsUpdated  int   `json:"chapterRowsUpdated"`
	FilesRemoved        int   `json:"filesRemoved"`
	BytesFreed          int64 `json:"bytesFreed"`
	AlreadyRemoved      int   `json:"alreadyRemoved"`
	BlockedFiles        int   `json:"blockedFiles"`
}

type cleanupVerifySummary struct {
	PlannedFiles       int `json:"plannedFiles"`
	VerifiedFiles      int `json:"verifiedFiles"`
	DownloadRows       int `json:"downloadRows"`
	ChapterRows        int `json:"chapterRows"`
	DuplicateFilesLeft int `json:"duplicateFilesLeft"`
	MissingKeepers     int `json:"missingKeepers"`
	MismatchedRows     int `json:"mismatchedRows"`
	BlockedFiles       int `json:"blockedFiles"`
}

func buildCleanupPlan(ctx context.Context, databasePath, downloadRoot, reportPath string) (duplicateCleanupPlan, error) {
	databasePath, err := filepath.Abs(databasePath)
	if err != nil {
		return duplicateCleanupPlan{}, fmt.Errorf("resolve database path: %w", err)
	}
	downloadRoot, err = filepath.Abs(downloadRoot)
	if err != nil {
		return duplicateCleanupPlan{}, fmt.Errorf("resolve download root: %w", err)
	}
	reportPath, err = filepath.Abs(reportPath)
	if err != nil {
		return duplicateCleanupPlan{}, fmt.Errorf("resolve report path: %w", err)
	}
	reportBytes, err := os.ReadFile(reportPath)
	if err != nil {
		return duplicateCleanupPlan{}, fmt.Errorf("read duplicate audit report: %w", err)
	}
	var audited report
	if err := json.Unmarshal(reportBytes, &audited); err != nil {
		return duplicateCleanupPlan{}, fmt.Errorf("decode duplicate audit report: %w", err)
	}
	if audited.Database != databasePath || audited.DownloadRoot != downloadRoot {
		return duplicateCleanupPlan{}, errors.New("audit report database or download root does not match the requested cleanup scope")
	}

	db, err := openReadOnly(databasePath)
	if err != nil {
		return duplicateCleanupPlan{}, fmt.Errorf("open library read-only: %w", err)
	}
	defer db.Close()
	sources, err := loadSources(ctx, db, "")
	if err != nil {
		return duplicateCleanupPlan{}, err
	}

	plan := duplicateCleanupPlan{
		Version: duplicateCleanupPlanVersion, Database: databasePath, DownloadRoot: downloadRoot, SourceReport: reportPath,
		Items: make([]duplicateCleanupItem, 0),
	}
	byDuplicatePath := make(map[string][]cleanupCandidate)
	for _, item := range audited.Pairs {
		if !item.SamePageSequence || item.Left.Path == item.Right.Path {
			continue
		}
		if item.Left.Primary == item.Right.Primary {
			if !item.Left.Primary {
				plan.Summary.ExactPairsWithoutPrimary++
			}
			continue
		}
		keeper, duplicate := item.Left, item.Right
		if !keeper.Primary {
			keeper, duplicate = duplicate, keeper
		}
		if keeper.TitleID != duplicate.TitleID || !strings.EqualFold(keeper.Language, duplicate.Language) || keeper.PageDigest == "" || keeper.PageDigest != duplicate.PageDigest || keeper.PageCount < 1 || keeper.PageCount != duplicate.PageCount {
			continue
		}
		byDuplicatePath[duplicate.Path] = append(byDuplicatePath[duplicate.Path], cleanupCandidate{
			titleID: item.TitleID, title: item.Title, chapterIdentity: item.ChapterIdentity, language: strings.ToLower(keeper.Language), digest: keeper.PageDigest,
			keeper: keeper, duplicate: duplicate,
		})
	}

	paths := make([]string, 0, len(byDuplicatePath))
	pathSet := make(map[string]struct{}, len(byDuplicatePath))
	for path := range byDuplicatePath {
		paths = append(paths, path)
		pathSet[path] = struct{}{}
	}
	sort.Strings(paths)
	downloadRefsByPath, chapterRefsByPath, err := loadCleanupPathReferences(ctx, db, pathSet)
	if err != nil {
		return duplicateCleanupPlan{}, err
	}
	for _, duplicatePath := range paths {
		candidates := byDuplicatePath[duplicatePath]
		item := duplicateCleanupItem{Status: "ready", DownloadRows: make([]downloadPathSnapshot, 0), ChapterRows: make([]chapterPathSnapshot, 0)}
		first := candidates[0]
		keeperPaths := make(map[string]archive)
		compatibleCandidates := true
		for _, candidate := range candidates {
			keeperPaths[candidate.keeper.Path] = candidate.keeper
			if candidate.titleID != first.titleID || candidate.digest != first.digest || !strings.EqualFold(candidate.language, first.language) ||
				!domain.SameCanonicalChapterTitle(canonicalAuditChapterTitle(candidate.duplicate.Connector, candidate.duplicate.ChapterTitle), canonicalAuditChapterTitle(first.duplicate.Connector, first.duplicate.ChapterTitle)) ||
				!domain.SameCanonicalChapterTitle(canonicalAuditChapterTitle(candidate.keeper.Connector, candidate.keeper.ChapterTitle), canonicalAuditChapterTitle(first.keeper.Connector, first.keeper.ChapterTitle)) {
				compatibleCandidates = false
			}
		}
		item.TitleID, item.Title, item.ChapterIdentity = first.titleID, first.title, first.chapterIdentity
		item.ChapterTitle, item.Language, item.PageDigest, item.PageCount = first.duplicate.ChapterTitle, first.language, first.digest, first.duplicate.PageCount
		if len(keeperPaths) != 1 {
			item.Status, item.Reason = "blocked", "the duplicate maps to more than one primary archive"
		} else if !compatibleCandidates {
			item.Status, item.Reason = "blocked", "exact pairs disagree on title, language, or chapter identity"
		} else {
			keeper := keeperPaths[first.keeper.Path]
			item.Keeper, err = snapshotArchive(keeper, downloadRoot)
			if err == nil {
				item.Duplicate, err = snapshotArchive(first.duplicate, downloadRoot)
			}
			if err != nil {
				item.Status, item.Reason = "blocked", err.Error()
			} else if item.Keeper.Path == item.Duplicate.Path || item.Keeper.PageDigest != item.Duplicate.PageDigest || item.Keeper.PageCount != item.Duplicate.PageCount {
				item.Status, item.Reason = "blocked", "keeper and duplicate archive no longer have the same ordered page bytes"
			} else if err := verifyKeeperDownload(ctx, db, sources, first, item.Keeper); err != nil {
				item.Status, item.Reason = "blocked", err.Error()
			} else if err := collectDuplicateReferences(sources, downloadRefsByPath[duplicatePath], chapterRefsByPath[duplicatePath], first, &item); err != nil {
				item.Status, item.Reason = "blocked", err.Error()
			} else if len(item.DownloadRows) == 0 {
				item.Status, item.Reason = "blocked", "duplicate archive has no exact downloaded chapter mapping"
			}
		}
		if item.Status == "ready" {
			plan.Summary.ReadyFiles++
			plan.Summary.PotentialBytes += item.Duplicate.Bytes
			plan.Summary.DownloadRows += len(item.DownloadRows)
			plan.Summary.ChapterRows += len(item.ChapterRows)
		} else {
			plan.Summary.BlockedFiles++
		}
		plan.Items = append(plan.Items, item)
	}
	plan.GeneratedAt = time.Now().UTC()
	return plan, nil
}

func snapshotArchive(record archive, root string) (duplicateFileSnapshot, error) {
	path, err := filepath.Abs(record.Path)
	if err != nil || !withinRoot(root, path) {
		return duplicateFileSnapshot{}, errors.New("archive path is outside the canonical Manga root")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return duplicateFileSnapshot{}, fmt.Errorf("inspect archive %q: %w", path, err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return duplicateFileSnapshot{}, errors.New("archive is not a regular non-symlink file")
	}
	if record.PageDigest == "" || record.PageCount < 1 || info.Size() != record.Bytes {
		return duplicateFileSnapshot{}, fmt.Errorf("archive size or audit fingerprint is missing: %s", path)
	}
	return duplicateFileSnapshot{
		Connector: record.Connector, MangaID: record.MangaID, TitleKey: record.TitleKey, Title: record.ChapterTitle,
		Path: path, Bytes: info.Size(), ModTimeUnixNano: info.ModTime().UnixNano(), PageCount: record.PageCount, PageDigest: record.PageDigest,
	}, nil
}

func verifyKeeperDownload(ctx context.Context, db *sql.DB, sources map[string]source, candidate cleanupCandidate, keeper duplicateFileSnapshot) error {
	currentSource, ok := sources[sourceKey(keeper.Connector, keeper.MangaID)]
	if !ok || currentSource.titleID != candidate.titleID || !currentSource.primary() {
		return errors.New("keeper source is no longer the canonical primary source")
	}
	var currentPath string
	if err := db.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, keeper.Connector, keeper.MangaID, keeper.TitleKey).Scan(&currentPath); err != nil {
		return fmt.Errorf("read keeper mapping: %w", err)
	}
	if filepath.Clean(currentPath) != keeper.Path {
		return errors.New("keeper chapter mapping changed since the audit")
	}
	return nil
}

type rowsQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadCleanupPathReferences(ctx context.Context, db rowsQueryer, selected map[string]struct{}) (map[string][]downloadPathSnapshot, map[string][]chapterPathSnapshot, error) {
	downloads := make(map[string][]downloadPathSnapshot, len(selected))
	rows, err := db.QueryContext(ctx, `SELECT connector,manga_id,title_key,title,download_path,page_count,file_size_bytes FROM downloaded_chapters WHERE download_path<>''`)
	if err != nil {
		return nil, nil, fmt.Errorf("read downloaded chapter path references: %w", err)
	}
	for rows.Next() {
		var ref downloadPathSnapshot
		if err := rows.Scan(&ref.Connector, &ref.MangaID, &ref.TitleKey, &ref.Title, &ref.Path, &ref.PageCount, &ref.FileSizeBytes); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		path, err := filepath.Abs(ref.Path)
		if err != nil {
			_ = rows.Close()
			return nil, nil, fmt.Errorf("resolve downloaded chapter path: %w", err)
		}
		if _, ok := selected[path]; ok {
			ref.Path = path
			downloads[path] = append(downloads[path], ref)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, nil, fmt.Errorf("iterate downloaded chapter path references: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}

	chapters := make(map[string][]chapterPathSnapshot, len(selected))
	rows, err = db.QueryContext(ctx, `SELECT connector,manga_id,chapter_id,title,language,state,download_path FROM chapters WHERE download_path<>''`)
	if err != nil {
		return nil, nil, fmt.Errorf("read chapter path references: %w", err)
	}
	for rows.Next() {
		var ref chapterPathSnapshot
		if err := rows.Scan(&ref.Connector, &ref.MangaID, &ref.ChapterID, &ref.Title, &ref.Language, &ref.State, &ref.Path); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		path, err := filepath.Abs(ref.Path)
		if err != nil {
			_ = rows.Close()
			return nil, nil, fmt.Errorf("resolve chapter path: %w", err)
		}
		if _, ok := selected[path]; ok {
			ref.Path = path
			chapters[path] = append(chapters[path], ref)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, nil, fmt.Errorf("iterate chapter path references: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	return downloads, chapters, nil
}

func collectDuplicateReferences(sources map[string]source, downloads []downloadPathSnapshot, chapters []chapterPathSnapshot, candidate cleanupCandidate, item *duplicateCleanupItem) error {
	for _, ref := range downloads {
		sourceRecord, ok := sources[sourceKey(ref.Connector, ref.MangaID)]
		if !ok || sourceRecord.titleID != candidate.titleID || sourceRecord.primary() || !strings.EqualFold(chapterLanguage(ref.TitleKey), candidate.language) ||
			!domain.SameCanonicalChapterTitle(canonicalAuditChapterTitle(ref.Connector, ref.Title), canonicalAuditChapterTitle(candidate.duplicate.Connector, candidate.duplicate.ChapterTitle)) {
			return errors.New("duplicate archive is shared by an unrelated or primary downloaded chapter; preserving it")
		}
		item.DownloadRows = append(item.DownloadRows, ref)
	}
	for _, ref := range chapters {
		sourceRecord, ok := sources[sourceKey(ref.Connector, ref.MangaID)]
		if !ok || sourceRecord.titleID != candidate.titleID || !strings.EqualFold(strings.TrimSpace(ref.Language), candidate.language) ||
			!domain.SameCanonicalChapterTitle(canonicalAuditChapterTitle(ref.Connector, ref.Title), canonicalAuditChapterTitle(candidate.duplicate.Connector, candidate.duplicate.ChapterTitle)) {
			return errors.New("duplicate archive is shared by an unrelated chapter row; preserving it")
		}
		if strings.EqualFold(ref.State, "downloading") {
			return errors.New("duplicate archive has an active download reference; preserving it")
		}
		item.ChapterRows = append(item.ChapterRows, ref)
	}
	return nil
}

func applyCleanupPlan(ctx context.Context, databasePath, downloadRoot, planPath string) (cleanupApplySummary, error) {
	databasePath, err := filepath.Abs(databasePath)
	if err != nil {
		return cleanupApplySummary{}, fmt.Errorf("resolve database path: %w", err)
	}
	downloadRoot, err = filepath.Abs(downloadRoot)
	if err != nil {
		return cleanupApplySummary{}, fmt.Errorf("resolve download root: %w", err)
	}
	planBytes, err := os.ReadFile(planPath)
	if err != nil {
		return cleanupApplySummary{}, fmt.Errorf("read cleanup plan: %w", err)
	}
	var plan duplicateCleanupPlan
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		return cleanupApplySummary{}, fmt.Errorf("decode cleanup plan: %w", err)
	}
	if plan.Version != duplicateCleanupPlanVersion || plan.Database != databasePath || plan.DownloadRoot != downloadRoot {
		return cleanupApplySummary{}, errors.New("cleanup plan version, database, or download root does not match")
	}

	ready := make([]duplicateCleanupItem, 0, plan.Summary.ReadyFiles)
	for _, item := range plan.Items {
		if item.Status == "ready" {
			ready = append(ready, item)
		}
	}
	summary := cleanupApplySummary{PlannedFiles: len(ready), BlockedFiles: plan.Summary.BlockedFiles}
	if len(ready) == 0 {
		return summary, nil
	}
	db, err := openReadWrite(databasePath)
	if err != nil {
		return summary, fmt.Errorf("open library read-write: %w", err)
	}
	defer db.Close()

	verified := make(map[string]bool)
	verifiedFiles := make(map[string]duplicateFileSnapshot)
	for _, item := range ready {
		if previous, ok := verifiedFiles[item.Keeper.Path]; ok {
			if previous.PageDigest != item.Keeper.PageDigest || previous.Bytes != item.Keeper.Bytes || previous.ModTimeUnixNano != item.Keeper.ModTimeUnixNano {
				return summary, fmt.Errorf("keeper snapshot disagrees across cleanup items for %q", item.Title)
			}
		} else {
			if err := verifySnapshotFile(item.Keeper, downloadRoot, false); err != nil {
				return summary, fmt.Errorf("verify keeper for %q: %w", item.Title, err)
			}
			verifiedFiles[item.Keeper.Path] = item.Keeper
		}
		if previous, ok := verifiedFiles[item.Duplicate.Path]; ok {
			if previous.PageDigest != item.Duplicate.PageDigest || previous.Bytes != item.Duplicate.Bytes || previous.ModTimeUnixNano != item.Duplicate.ModTimeUnixNano {
				return summary, fmt.Errorf("duplicate snapshot disagrees across cleanup items for %q", item.Title)
			}
		} else {
			if err := verifySnapshotFile(item.Duplicate, downloadRoot, true); err != nil && !errors.Is(err, os.ErrNotExist) {
				return summary, fmt.Errorf("verify duplicate for %q: %w", item.Title, err)
			}
			verifiedFiles[item.Duplicate.Path] = item.Duplicate
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return summary, fmt.Errorf("begin cleanup transaction: %w", err)
	}
	defer tx.Rollback()
	for _, item := range ready {
		if err := verifyCurrentDownloadRef(ctx, tx, item.Keeper); err != nil {
			return summary, fmt.Errorf("verify keeper mapping for %q: %w", item.Title, err)
		}
		for _, ref := range item.DownloadRows {
			currentPath, pageCount, fileSize, err := readDownloadRef(ctx, tx, ref)
			if errors.Is(err, sql.ErrNoRows) {
				return summary, fmt.Errorf("planned downloaded chapter disappeared for %q", item.Title)
			}
			if err != nil {
				return summary, fmt.Errorf("read planned downloaded chapter for %q: %w", item.Title, err)
			}
			if filepath.Clean(currentPath) != filepath.Clean(ref.Path) && filepath.Clean(currentPath) != item.Keeper.Path {
				return summary, fmt.Errorf("downloaded chapter path changed unexpectedly for %q", item.Title)
			}
			if filepath.Clean(currentPath) != item.Keeper.Path || pageCount != item.Keeper.PageCount || fileSize != item.Keeper.Bytes {
				result, err := tx.ExecContext(ctx, `UPDATE downloaded_chapters SET download_path=?,page_count=?,file_size_bytes=? WHERE connector=? AND manga_id=? AND title_key=? AND download_path=?`,
					item.Keeper.Path, item.Keeper.PageCount, item.Keeper.Bytes, ref.Connector, ref.MangaID, ref.TitleKey, currentPath)
				if err != nil {
					return summary, fmt.Errorf("update downloaded chapter path for %q: %w", item.Title, err)
				}
				changed, err := result.RowsAffected()
				if err != nil || changed != 1 {
					return summary, fmt.Errorf("update downloaded chapter path for %q affected %d rows: %v", item.Title, changed, err)
				}
				summary.DatabaseRowsUpdated++
			}
		}
		for _, ref := range item.ChapterRows {
			var currentPath, state string
			err := tx.QueryRowContext(ctx, `SELECT download_path,state FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language).Scan(&currentPath, &state)
			if errors.Is(err, sql.ErrNoRows) {
				return summary, fmt.Errorf("planned chapter row disappeared for %q", item.Title)
			}
			if err != nil {
				return summary, fmt.Errorf("read planned chapter row for %q: %w", item.Title, err)
			}
			if strings.EqualFold(state, "downloading") {
				return summary, fmt.Errorf("chapter became active while applying the plan for %q", item.Title)
			}
			if filepath.Clean(currentPath) != filepath.Clean(ref.Path) && filepath.Clean(currentPath) != item.Keeper.Path {
				return summary, fmt.Errorf("chapter path changed unexpectedly for %q", item.Title)
			}
			if filepath.Clean(currentPath) != item.Keeper.Path {
				result, err := tx.ExecContext(ctx, `UPDATE chapters SET download_path=? WHERE connector=? AND manga_id=? AND chapter_id=? AND language=? AND download_path=?`,
					item.Keeper.Path, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language, currentPath)
				if err != nil {
					return summary, fmt.Errorf("update chapter path for %q: %w", item.Title, err)
				}
				changed, err := result.RowsAffected()
				if err != nil || changed != 1 {
					return summary, fmt.Errorf("update chapter path for %q affected %d rows: %v", item.Title, changed, err)
				}
				summary.ChapterRowsUpdated++
			}
		}
		verified[item.Duplicate.Path] = true
	}
	selectedPaths := make(map[string]struct{}, len(verified))
	for path := range verified {
		selectedPaths[path] = struct{}{}
	}
	remainingDownloads, remainingChapters, err := loadCleanupPathReferences(ctx, tx, selectedPaths)
	if err != nil {
		return summary, fmt.Errorf("verify duplicate path references: %w", err)
	}
	for path := range selectedPaths {
		remaining := len(remainingDownloads[path]) + len(remainingChapters[path])
		if remaining != 0 {
			return summary, fmt.Errorf("duplicate archive %q still has %d database references", path, remaining)
		}
	}
	if err := tx.Commit(); err != nil {
		return summary, fmt.Errorf("commit duplicate mapping updates: %w", err)
	}
	remainingDownloads, remainingChapters, err = loadCleanupPathReferences(ctx, db, selectedPaths)
	if err != nil {
		return summary, fmt.Errorf("recheck duplicate path references before removal: %w", err)
	}

	for _, item := range ready {
		if !verified[item.Duplicate.Path] {
			continue
		}
		info, err := os.Lstat(item.Duplicate.Path)
		if errors.Is(err, os.ErrNotExist) {
			summary.AlreadyRemoved++
			continue
		}
		if err != nil {
			return summary, fmt.Errorf("inspect duplicate after remapping %q: %w", item.Duplicate.Path, err)
		}
		if err := verifySnapshotInfo(item.Duplicate, info, true); err != nil {
			return summary, fmt.Errorf("duplicate changed after remapping %q; file preserved: %w", item.Duplicate.Path, err)
		}
		remaining := len(remainingDownloads[item.Duplicate.Path]) + len(remainingChapters[item.Duplicate.Path])
		if remaining != 0 {
			return summary, fmt.Errorf("duplicate archive %q gained %d database references after remapping; file preserved", item.Duplicate.Path, remaining)
		}
		pageResult := pageDigest(item.Duplicate.Path, map[string]digestResult{})
		if pageResult.err != "" || pageResult.digest != item.Duplicate.PageDigest || pageResult.count != item.Duplicate.PageCount {
			return summary, fmt.Errorf("duplicate archive %q changed before removal; file preserved", item.Duplicate.Path)
		}
		if err := os.Remove(item.Duplicate.Path); err != nil {
			return summary, fmt.Errorf("remove verified duplicate archive %q: %w", item.Duplicate.Path, err)
		}
		summary.FilesRemoved++
		summary.BytesFreed += item.Duplicate.Bytes
	}
	return summary, nil
}

func verifyCleanupPlan(ctx context.Context, databasePath, downloadRoot, planPath string) (cleanupVerifySummary, error) {
	databasePath, err := filepath.Abs(databasePath)
	if err != nil {
		return cleanupVerifySummary{}, fmt.Errorf("resolve database path: %w", err)
	}
	downloadRoot, err = filepath.Abs(downloadRoot)
	if err != nil {
		return cleanupVerifySummary{}, fmt.Errorf("resolve download root: %w", err)
	}
	planBytes, err := os.ReadFile(planPath)
	if err != nil {
		return cleanupVerifySummary{}, fmt.Errorf("read cleanup plan: %w", err)
	}
	var plan duplicateCleanupPlan
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		return cleanupVerifySummary{}, fmt.Errorf("decode cleanup plan: %w", err)
	}
	if plan.Version != duplicateCleanupPlanVersion || plan.Database != databasePath || plan.DownloadRoot != downloadRoot {
		return cleanupVerifySummary{}, errors.New("cleanup plan version, database, or download root does not match")
	}
	db, err := openReadOnly(databasePath)
	if err != nil {
		return cleanupVerifySummary{}, fmt.Errorf("open library read-only: %w", err)
	}
	defer db.Close()
	summary := cleanupVerifySummary{BlockedFiles: plan.Summary.BlockedFiles}
	var problems []string
	selectedPaths := make(map[string]struct{}, plan.Summary.ReadyFiles)
	for _, item := range plan.Items {
		if item.Status == "ready" {
			selectedPaths[item.Duplicate.Path] = struct{}{}
		}
	}
	remainingDownloads, remainingChapters, err := loadCleanupPathReferences(ctx, db, selectedPaths)
	if err != nil {
		return summary, fmt.Errorf("read duplicate path references: %w", err)
	}
	for _, item := range plan.Items {
		if item.Status != "ready" {
			continue
		}
		summary.PlannedFiles++
		if !withinRoot(downloadRoot, item.Duplicate.Path) || !withinRoot(downloadRoot, item.Keeper.Path) {
			problems = append(problems, fmt.Sprintf("path outside reviewed root for %q", item.Title))
			continue
		}
		if _, err := os.Lstat(item.Duplicate.Path); err == nil {
			summary.DuplicateFilesLeft++
			problems = append(problems, fmt.Sprintf("duplicate file remains: %s", item.Duplicate.Path))
		} else if !errors.Is(err, os.ErrNotExist) {
			problems = append(problems, fmt.Sprintf("inspect duplicate %s: %v", item.Duplicate.Path, err))
		}
		keeperInfo, err := os.Lstat(item.Keeper.Path)
		if err != nil || !keeperInfo.Mode().IsRegular() || keeperInfo.Mode()&os.ModeSymlink != 0 || keeperInfo.Size() != item.Keeper.Bytes {
			summary.MissingKeepers++
			problems = append(problems, fmt.Sprintf("keeper is unavailable or changed for %q", item.Title))
		}
		remaining := len(remainingDownloads[item.Duplicate.Path]) + len(remainingChapters[item.Duplicate.Path])
		if remaining != 0 {
			summary.MismatchedRows += remaining
			problems = append(problems, fmt.Sprintf("duplicate path still has %d database references for %q", remaining, item.Title))
		}
		for _, ref := range item.DownloadRows {
			path, pages, bytes, err := readDownloadRef(ctx, db, ref)
			if err != nil || filepath.Clean(path) != item.Keeper.Path || pages != item.Keeper.PageCount || bytes != item.Keeper.Bytes {
				summary.MismatchedRows++
				problems = append(problems, fmt.Sprintf("downloaded chapter mapping does not match keeper for %q", item.Title))
				continue
			}
			summary.DownloadRows++
		}
		for _, ref := range item.ChapterRows {
			var path string
			if err := db.QueryRowContext(ctx, `SELECT download_path FROM chapters WHERE connector=? AND manga_id=? AND chapter_id=? AND language=?`, ref.Connector, ref.MangaID, ref.ChapterID, ref.Language).Scan(&path); err != nil || filepath.Clean(path) != item.Keeper.Path {
				summary.MismatchedRows++
				problems = append(problems, fmt.Sprintf("chapter mapping does not match keeper for %q", item.Title))
				continue
			}
			summary.ChapterRows++
		}
		summary.VerifiedFiles++
	}
	if len(problems) > 0 {
		return summary, errors.New(strings.Join(problems, "; "))
	}
	return summary, nil
}

func verifySnapshotFile(snapshot duplicateFileSnapshot, root string, allowMissing bool) error {
	if !withinRoot(root, snapshot.Path) {
		return errors.New("archive path is outside the canonical Manga root")
	}
	info, err := os.Lstat(snapshot.Path)
	if err != nil {
		if allowMissing && errors.Is(err, os.ErrNotExist) {
			return os.ErrNotExist
		}
		return err
	}
	if err := verifySnapshotInfo(snapshot, info, true); err != nil {
		return err
	}
	result := pageDigest(snapshot.Path, map[string]digestResult{})
	if result.err != "" || result.digest != snapshot.PageDigest || result.count != snapshot.PageCount {
		return errors.New("ordered page bytes differ from the reviewed cleanup plan")
	}
	return nil
}

func verifySnapshotInfo(snapshot duplicateFileSnapshot, info os.FileInfo, checkMTime bool) error {
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() != snapshot.Bytes {
		return errors.New("file type or size differs from the reviewed cleanup plan")
	}
	if checkMTime && info.ModTime().UnixNano() != snapshot.ModTimeUnixNano {
		return errors.New("file modification time differs from the reviewed cleanup plan")
	}
	return nil
}

func openReadWrite(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absolute)}).String() + "?mode=rw&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout=10000; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func verifyCurrentDownloadRef(ctx context.Context, tx *sql.Tx, snapshot duplicateFileSnapshot) error {
	var path string
	if err := tx.QueryRowContext(ctx, `SELECT download_path FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, snapshot.Connector, snapshot.MangaID, snapshot.TitleKey).Scan(&path); err != nil {
		return err
	}
	if filepath.Clean(path) != snapshot.Path {
		return errors.New("chapter path no longer matches the reviewed plan")
	}
	return nil
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readDownloadRef(ctx context.Context, tx rowQueryer, ref downloadPathSnapshot) (string, int, int64, error) {
	var path string
	var pageCount int
	var fileSize int64
	err := tx.QueryRowContext(ctx, `SELECT download_path,page_count,file_size_bytes FROM downloaded_chapters WHERE connector=? AND manga_id=? AND title_key=?`, ref.Connector, ref.MangaID, ref.TitleKey).Scan(&path, &pageCount, &fileSize)
	return path, pageCount, fileSize, err
}

func writeJSONExclusive(path string, value any) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve output path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0o700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	file, err := os.OpenFile(absolute, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create output without overwriting: %w", err)
	}
	if err := json.NewEncoder(file).Encode(value); err != nil {
		_ = file.Close()
		_ = os.Remove(absolute)
		return fmt.Errorf("write output: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(absolute)
		return fmt.Errorf("sync output: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(absolute)
		return fmt.Errorf("close output: %w", err)
	}
	return nil
}
