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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/internal/backuppath"
	"github.com/kokizzu/hakuneko-modern/model"
)

const planVersion = 1

type legacyChaptermark struct {
	ConnectorID  string          `json:"connectorID"`
	MangaID      json.RawMessage `json:"mangaID"`
	ChapterID    json.RawMessage `json:"chapterID"`
	ChapterTitle string          `json:"chapterTitle"`
}

type backfillPlan struct {
	Version      int         `json:"version"`
	CreatedAt    time.Time   `json:"createdAt"`
	DatabasePath string      `json:"databasePath"`
	SourcePath   string      `json:"sourcePath"`
	SourceSHA256 string      `json:"sourceSha256"`
	Summary      planSummary `json:"summary"`
	Items        []planItem  `json:"items"`
}

type planSummary struct {
	LegacyMarkers             int `json:"legacyMarkers"`
	CurrentBookmarks          int `json:"currentBookmarks"`
	MatchedBookmarks          int `json:"matchedBookmarks"`
	Proposed                  int `json:"proposed"`
	AlreadyAtOrPastMarker     int `json:"alreadyAtOrPastMarker"`
	Unbookmarked              int `json:"unbookmarked"`
	NoCachedChapterMatch      int `json:"noCachedChapterMatch"`
	AmbiguousChapterMatch     int `json:"ambiguousChapterMatch"`
	CurrentProgressUnmappable int `json:"currentProgressUnmappable"`
}

type planItem struct {
	Connector    string                 `json:"connector"`
	MangaID      string                 `json:"mangaId"`
	Title        string                 `json:"title"`
	ChapterID    string                 `json:"chapterId"`
	TitleKey     string                 `json:"titleKey"`
	ChapterTitle string                 `json:"chapterTitle"`
	Language     string                 `json:"language"`
	Status       string                 `json:"status"`
	Expected     *model.ReadingProgress `json:"expected,omitempty"`
}

type applyReport struct {
	Planned          int      `json:"planned"`
	Applied          int      `json:"applied"`
	AlreadyApplied   int      `json:"alreadyApplied"`
	ChangedSincePlan int      `json:"changedSincePlan"`
	ChapterChanged   int      `json:"chapterChangedSincePlan"`
	Failed           int      `json:"failed"`
	Errors           []string `json:"errors,omitempty"`
}

type resolvedChapter struct {
	ID       string
	Title    string
	Language string
}

func main() {
	databasePath := flag.String("database", "", "HakuNeko Go SQLite database")
	sourcePath := flag.String("source", "", "legacy HakuNeko chaptermarks JSON")
	planOutput := flag.String("plan-output", "", "path to create the reviewed backfill plan")
	planPath := flag.String("plan", "", "previously reviewed plan to apply")
	backupPath := flag.String("backup", "", "verified pre-apply SQLite backup")
	apply := flag.Bool("apply", false, "apply the reviewed plan with optimistic progress checks")
	flag.Parse()
	if err := run(*databasePath, *sourcePath, *planOutput, *planPath, *backupPath, *apply); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(databasePath, sourcePath, planOutput, planPath, backupPath string, apply bool) error {
	cfg, err := conf.Load()
	if err != nil {
		return err
	}
	if strings.TrimSpace(databasePath) == "" {
		databasePath = cfg.DatabasePath
	}
	if strings.TrimSpace(sourcePath) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		sourcePath = filepath.Join(home, ".config", "hakuneko-desktop", "hakuneko.chaptermarks")
	}
	if apply {
		if strings.TrimSpace(planPath) == "" || strings.TrimSpace(backupPath) == "" {
			return errors.New("--apply requires both --plan and --backup")
		}
		return applyReviewedPlan(databasePath, sourcePath, planPath, backupPath)
	}
	if strings.TrimSpace(planOutput) == "" {
		return errors.New("--plan-output is required when creating a plan")
	}
	ctx := context.Background()
	store, err := model.OpenExisting(databasePath)
	if err != nil {
		return err
	}
	defer store.Close()
	plan, err := buildPlan(ctx, store, databasePath, sourcePath)
	if err != nil {
		return err
	}
	if err := writePlan(planOutput, plan); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Path    string      `json:"plan"`
		Summary planSummary `json:"summary"`
	}{Path: planOutput, Summary: plan.Summary})
}

func buildPlan(ctx context.Context, store *model.Store, databasePath, sourcePath string) (backfillPlan, error) {
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return backfillPlan{}, fmt.Errorf("read legacy chaptermarks: %w", err)
	}
	var marks []legacyChaptermark
	if err := json.Unmarshal(data, &marks); err != nil {
		return backfillPlan{}, fmt.Errorf("decode legacy chaptermarks: %w", err)
	}

	absDB, err := filepath.Abs(databasePath)
	if err != nil {
		return backfillPlan{}, err
	}
	absSource, err := filepath.Abs(sourcePath)
	if err != nil {
		return backfillPlan{}, err
	}
	bookmarks := make(map[string]model.Bookmark)
	for offset := 0; ; offset += 500 {
		batch, total, err := store.ListBookmarks(ctx, "", "", 500, offset)
		if err != nil {
			return backfillPlan{}, fmt.Errorf("list current bookmarks: %w", err)
		}
		for _, bookmark := range batch {
			bookmarks[identityKey(bookmark.Connector, bookmark.MangaID)] = bookmark
		}
		if len(bookmarks) >= total || len(batch) == 0 {
			break
		}
	}

	plan := backfillPlan{
		Version: planVersion, CreatedAt: time.Now().UTC(), DatabasePath: absDB,
		SourcePath: absSource, SourceSHA256: sha256Hex(data),
		Summary: planSummary{LegacyMarkers: len(marks), CurrentBookmarks: len(bookmarks)},
		Items:   make([]planItem, 0),
	}
	seen := make(map[string]struct{}, len(marks))
	for _, mark := range marks {
		connector := strings.ToLower(strings.TrimSpace(mark.ConnectorID))
		mangaID, err := scalarString(mark.MangaID)
		if err != nil || connector == "" || mangaID == "" || strings.TrimSpace(mark.ChapterTitle) == "" {
			return backfillPlan{}, fmt.Errorf("legacy chaptermark has an invalid connector, manga ID, or chapter title")
		}
		chapterID, err := scalarString(mark.ChapterID)
		if err != nil {
			return backfillPlan{}, fmt.Errorf("legacy chaptermark %s/%s has an invalid chapter ID: %w", connector, mangaID, err)
		}
		key := identityKey(connector, mangaID)
		if _, duplicate := seen[key]; duplicate {
			return backfillPlan{}, fmt.Errorf("legacy chaptermarks contain duplicate title marker %s/%s", connector, mangaID)
		}
		seen[key] = struct{}{}

		bookmark, exists := bookmarks[key]
		if !exists {
			plan.Summary.Unbookmarked++
			continue
		}
		plan.Summary.MatchedBookmarks++

		chapters, err := store.ListCachedChapters(ctx, connector, mangaID)
		if err != nil {
			return backfillPlan{}, fmt.Errorf("read cached chapters for %s/%s: %w", connector, mangaID, err)
		}
		sortChapters(chapters)
		chapter, matchState := resolveLegacyChapter(chapterID, mark.ChapterTitle, chapters)
		if matchState == "ambiguous" {
			plan.Summary.AmbiguousChapterMatch++
			continue
		}
		if matchState != "matched" {
			plan.Summary.NoCachedChapterMatch++
			continue
		}
		titleKey := domain.ChapterTitleKey(chapter.Title, chapter.Language)
		if titleKey == "" {
			plan.Summary.NoCachedChapterMatch++
			continue
		}

		current, hasCurrent, err := store.GetReadingProgress(ctx, connector, mangaID)
		if err != nil {
			return backfillPlan{}, fmt.Errorf("read current progress for %s/%s: %w", connector, mangaID, err)
		}
		if hasCurrent {
			currentChapter, currentState := resolveProgressChapter(current, chapters)
			if currentState != "matched" || !sameLanguage(chapter.Language, currentChapter.Language) {
				plan.Summary.CurrentProgressUnmappable++
				continue
			}
			if model.CompareChapterTitles(chapter.Title, currentChapter.Title) <= 0 {
				plan.Summary.AlreadyAtOrPastMarker++
				continue
			}
		}

		status := model.ReadingStatusStarted
		readKeys, err := store.ListChapterReadTitleKeys(ctx, connector, mangaID)
		if err != nil {
			return backfillPlan{}, fmt.Errorf("read per-chapter completion state for %s/%s: %w", connector, mangaID, err)
		}
		if readKeys[titleKey] {
			status = model.ReadingStatusRead
		}
		var expected *model.ReadingProgress
		if hasCurrent {
			expected = &current
		}
		plan.Items = append(plan.Items, planItem{
			Connector: connector, MangaID: mangaID, Title: bookmark.Title,
			ChapterID: chapter.ID, TitleKey: titleKey, ChapterTitle: chapter.Title,
			Language: chapter.Language, Status: status, Expected: expected,
		})
	}
	plan.Summary.Proposed = len(plan.Items)
	return plan, nil
}

func resolveLegacyChapter(chapterID, chapterTitle string, chapters []model.CachedChapter) (resolvedChapter, string) {
	byID := make([]model.CachedChapter, 0, 1)
	if chapterID != "" {
		for _, chapter := range chapters {
			if chapter.ID == chapterID {
				byID = append(byID, chapter)
			}
		}
	}
	if len(byID) == 1 {
		return resolvedChapter{ID: byID[0].ID, Title: byID[0].Title, Language: byID[0].Language}, "matched"
	}
	if len(byID) > 1 {
		matches := matchingTitles(chapterTitle, byID)
		return oneChapter(matches)
	}
	return oneChapter(matchingTitles(chapterTitle, chapters))
}

func resolveProgressChapter(progress model.ReadingProgress, chapters []model.CachedChapter) (resolvedChapter, string) {
	byID := make([]model.CachedChapter, 0, 1)
	if progress.ChapterID != "" {
		for _, chapter := range chapters {
			if chapter.ID == progress.ChapterID {
				byID = append(byID, chapter)
			}
		}
	}
	if len(byID) == 1 {
		return resolvedChapter{ID: byID[0].ID, Title: byID[0].Title, Language: byID[0].Language}, "matched"
	}
	if len(byID) > 1 {
		byTitleKey := matchingTitleKey(progress.TitleKey, byID)
		if chapter, state := oneChapter(byTitleKey); state == "matched" {
			return chapter, state
		}
	}
	byTitleKey := matchingTitleKey(progress.TitleKey, chapters)
	if len(byTitleKey) == 1 {
		return oneChapter(byTitleKey)
	}
	if len(byTitleKey) > 1 {
		return resolvedChapter{}, "ambiguous"
	}
	return oneChapter(matchingTitles(progress.ChapterTitle, chapters))
}

func matchingTitles(title string, chapters []model.CachedChapter) []model.CachedChapter {
	key := domain.NormalizeChapterTitle(title)
	if key == "" {
		return nil
	}
	matches := make([]model.CachedChapter, 0, 1)
	for _, chapter := range chapters {
		if domain.NormalizeChapterTitle(chapter.Title) == key {
			matches = append(matches, chapter)
		}
	}
	return matches
}

func matchingTitleKey(titleKey string, chapters []model.CachedChapter) []model.CachedChapter {
	titleKey = strings.TrimSpace(titleKey)
	if titleKey == "" {
		return nil
	}
	matches := make([]model.CachedChapter, 0, 1)
	for _, chapter := range chapters {
		if domain.ChapterTitleKey(chapter.Title, chapter.Language) == titleKey {
			matches = append(matches, chapter)
		}
	}
	return matches
}

func oneChapter(chapters []model.CachedChapter) (resolvedChapter, string) {
	switch len(chapters) {
	case 0:
		return resolvedChapter{}, "missing"
	case 1:
		return resolvedChapter{ID: chapters[0].ID, Title: chapters[0].Title, Language: chapters[0].Language}, "matched"
	default:
		return resolvedChapter{}, "ambiguous"
	}
}

func sameLanguage(left, right string) bool {
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

func identityKey(connector, mangaID string) string {
	return strings.ToLower(strings.TrimSpace(connector)) + "\x00" + strings.TrimSpace(mangaID)
}

func scalarString(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed), nil
	case json.Number:
		return typed.String(), nil
	default:
		return "", fmt.Errorf("expected a string or number, got %T", value)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writePlan(path string, plan backfillPlan) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("plan output already exists; choose a new path: %s", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect plan output: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create plan directory: %w", err)
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".building"
	if _, err := os.Lstat(tmp); err == nil {
		return fmt.Errorf("temporary plan path already exists; preserve it and choose a new plan path: %s", tmp)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect temporary plan path: %w", err)
	}
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write plan: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("publish plan: %w", err)
	}
	return nil
}

func applyReviewedPlan(databasePath, sourcePath, planPath, backupPath string) error {
	planData, err := os.ReadFile(planPath)
	if err != nil {
		return fmt.Errorf("read reviewed plan: %w", err)
	}
	var plan backfillPlan
	if err := json.Unmarshal(planData, &plan); err != nil {
		return fmt.Errorf("decode reviewed plan: %w", err)
	}
	if plan.Version != planVersion {
		return fmt.Errorf("unsupported backfill plan version %d", plan.Version)
	}
	absDB, err := filepath.Abs(databasePath)
	if err != nil {
		return err
	}
	absSource, err := filepath.Abs(sourcePath)
	if err != nil {
		return err
	}
	if plan.DatabasePath != absDB || plan.SourcePath != absSource {
		return errors.New("database or legacy source differs from the reviewed plan")
	}
	sourceData, err := os.ReadFile(sourcePath)
	if err != nil {
		return fmt.Errorf("re-read legacy chaptermarks: %w", err)
	}
	if sha256Hex(sourceData) != plan.SourceSHA256 {
		return errors.New("legacy chaptermarks changed after the reviewed plan was created")
	}
	if err := verifyBackup(backupPath, absDB, plan.CreatedAt); err != nil {
		return fmt.Errorf("pre-apply backup is not valid: %w", err)
	}
	store, err := model.OpenExisting(databasePath)
	if err != nil {
		return err
	}
	defer store.Close()
	report := applyReport{Planned: len(plan.Items)}
	for _, item := range plan.Items {
		bookmark, err := store.GetBookmark(context.Background(), item.Connector, item.MangaID)
		if err != nil || bookmark.Title != item.Title {
			report.ChangedSincePlan++
			continue
		}
		chapters, err := store.ListCachedChapters(context.Background(), item.Connector, item.MangaID)
		if err != nil {
			report.Failed++
			report.Errors = append(report.Errors, fmt.Sprintf("%s / %s: load chapter cache: %v", item.Connector, item.Title, err))
			continue
		}
		resolved, state := resolveLegacyChapter(item.ChapterID, item.ChapterTitle, chapters)
		if state != "matched" || resolved.ID != item.ChapterID || domain.ChapterTitleKey(resolved.Title, resolved.Language) != item.TitleKey {
			report.ChapterChanged++
			continue
		}
		current, found, err := store.GetReadingProgress(context.Background(), item.Connector, item.MangaID)
		if err != nil {
			report.Failed++
			report.Errors = append(report.Errors, fmt.Sprintf("%s / %s: read progress: %v", item.Connector, item.Title, err))
			continue
		}
		next := model.ReadingProgress{Connector: item.Connector, MangaID: item.MangaID, ChapterID: item.ChapterID, TitleKey: item.TitleKey, ChapterTitle: item.ChapterTitle, Status: item.Status, Page: 1}
		if found && sameTarget(current, next) {
			report.AlreadyApplied++
			continue
		}
		if (item.Expected == nil && found) || (item.Expected != nil && (!found || !sameProgress(current, *item.Expected))) {
			report.ChangedSincePlan++
			continue
		}
		applied, err := store.BackfillReadingProgressIfUnchanged(context.Background(), next, item.Expected)
		if err != nil {
			report.Failed++
			report.Errors = append(report.Errors, fmt.Sprintf("%s / %s: apply progress: %v", item.Connector, item.Title, err))
			continue
		}
		if applied {
			report.Applied++
		} else {
			current, found, readErr := store.GetReadingProgress(context.Background(), item.Connector, item.MangaID)
			if readErr != nil {
				report.Failed++
				report.Errors = append(report.Errors, fmt.Sprintf("%s / %s: verify progress after concurrent update: %v", item.Connector, item.Title, readErr))
			} else if found && sameTarget(current, next) {
				report.AlreadyApplied++
			} else {
				report.ChangedSincePlan++
			}
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if report.Failed > 0 {
		return fmt.Errorf("%d reading-history updates failed; completed rows are preserved and the same plan is safe to resume", report.Failed)
	}
	return nil
}

func sameTarget(current model.ReadingProgress, planned model.ReadingProgress) bool {
	return current.Connector == planned.Connector && current.MangaID == planned.MangaID && current.ChapterID == planned.ChapterID && current.TitleKey == planned.TitleKey && current.ChapterTitle == planned.ChapterTitle && current.Status == planned.Status && current.Page == planned.Page
}

func sameProgress(left, right model.ReadingProgress) bool {
	return left.Connector == right.Connector && left.MangaID == right.MangaID && left.ChapterID == right.ChapterID && left.TitleKey == right.TitleKey && left.ChapterTitle == right.ChapterTitle && left.Status == right.Status && left.Page == right.Page && left.UpdatedAt.Unix() == right.UpdatedAt.Unix()
}

func verifyBackup(path, databasePath string, planCreated time.Time) error {
	if err := backuppath.CheckUserHome(path); err != nil {
		return err
	}
	backupPath, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if backupPath == databasePath {
		return errors.New("backup path equals the live database path")
	}
	info, err := os.Stat(backupPath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("backup must be a nonempty regular file")
	}
	if info.ModTime().Before(planCreated) {
		return errors.New("backup predates the reviewed backfill plan")
	}
	db, err := sql.Open("sqlite", backupPath)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return fmt.Errorf("SQLite integrity_check returned %q", integrity)
	}
	return nil
}

func sortChapters(chapters []model.CachedChapter) {
	sort.SliceStable(chapters, func(i, j int) bool {
		if comparison := model.CompareChapterTitles(chapters[i].Title, chapters[j].Title); comparison != 0 {
			return comparison < 0
		}
		if chapters[i].Language != chapters[j].Language {
			return chapters[i].Language < chapters[j].Language
		}
		return chapters[i].ID < chapters[j].ID
	})
}
