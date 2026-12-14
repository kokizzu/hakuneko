package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

const defaultConnector = "mangakatana"

type plan struct {
	Version   int        `json:"version"`
	Connector string     `json:"connector"`
	CreatedAt time.Time  `json:"createdAt"`
	Items     []planItem `json:"items"`
}

type planItem struct {
	Connector string   `json:"connector"`
	MangaID   string   `json:"mangaId"`
	Title     string   `json:"title"`
	OldTags   []string `json:"oldTags"`
}

type report struct {
	Version    int          `json:"version"`
	PlanSHA256 string       `json:"planSha256"`
	StartedAt  time.Time    `json:"startedAt"`
	UpdatedAt  time.Time    `json:"updatedAt"`
	Items      []reportItem `json:"items"`
}

type reportItem struct {
	Connector string    `json:"connector"`
	MangaID   string    `json:"mangaId"`
	Title     string    `json:"title"`
	OldTags   []string  `json:"oldTags"`
	NewTags   []string  `json:"newTags,omitempty"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("refresh-bookmark-tags", flag.ContinueOnError)
	mode := flags.String("mode", "plan", "plan, apply, or verify")
	connector := flags.String("connector", defaultConnector, "bookmark connector ID")
	mangaID := flags.String("manga-id", "", "optional exact bookmark ID to include in the plan")
	databasePath := flags.String("database", filepath.Join(userHome(), ".local", "share", "hakuneko-go", "library.sqlite"), "HakuNeko SQLite database")
	planPath := flags.String("plan", "", "durable plan JSON path")
	reportPath := flags.String("report", "", "durable progress report JSON path")
	delayMS := flags.Int("delay-ms", 900, "wait between source requests during apply")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *planPath == "" {
		return errors.New("--plan is required")
	}
	if (*mode == "apply" || *mode == "verify") && *reportPath == "" {
		return errors.New("--report is required for apply and verify")
	}
	if *delayMS < 0 || *delayMS > 60000 {
		return errors.New("--delay-ms must be between 0 and 60000")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	store, err := model.Open(*databasePath)
	if err != nil {
		return fmt.Errorf("open library database: %w", err)
	}
	defer store.Close()

	switch *mode {
	case "plan":
		return writePlan(ctx, store, *databasePath, *planPath, *connector, *mangaID)
	case "apply":
		return applyPlan(ctx, store, *databasePath, *planPath, *reportPath, *connector, time.Duration(*delayMS)*time.Millisecond)
	case "verify":
		return verifyReport(ctx, store, *planPath, *reportPath, *connector)
	default:
		return fmt.Errorf("unsupported mode %q", *mode)
	}
}

func writePlan(ctx context.Context, store *model.Store, databasePath, planPath, connector, mangaID string) error {
	if strings.TrimSpace(connector) == "" {
		return errors.New("--connector must not be empty")
	}
	if _, err := os.Stat(planPath); err == nil {
		return fmt.Errorf("plan already exists at %s; choose a new path to preserve it", planPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect plan path: %w", err)
	}
	items := make([]planItem, 0)
	mangaID = strings.TrimSpace(mangaID)
	if mangaID != "" {
		bookmark, err := store.GetBookmark(ctx, connector, mangaID)
		if err != nil {
			return fmt.Errorf("read %s bookmark %s: %w", connector, mangaID, err)
		}
		items = append(items, planItem{Connector: bookmark.Connector, MangaID: bookmark.MangaID, Title: bookmark.Title, OldTags: append([]string(nil), bookmark.Tags...)})
	} else {
		total := 0
		for offset := 0; offset < total || offset == 0; offset += 500 {
			batch, count, err := store.ListBookmarks(ctx, "", connector, 500, offset)
			if err != nil {
				return fmt.Errorf("list %s bookmarks: %w", connector, err)
			}
			if offset == 0 {
				total = count
			}
			for _, bookmark := range batch {
				items = append(items, planItem{Connector: bookmark.Connector, MangaID: bookmark.MangaID, Title: bookmark.Title, OldTags: append([]string(nil), bookmark.Tags...)})
			}
			if len(batch) == 0 || offset+len(batch) >= total {
				break
			}
		}
		if len(items) != total {
			return fmt.Errorf("planned %d bookmarks, database reported %d", len(items), total)
		}
	}
	result := plan{Version: 1, Connector: connector, CreatedAt: time.Now().UTC(), Items: items}
	if err := writeJSONAtomic(planPath, result); err != nil {
		return err
	}
	if mangaID != "" {
		fmt.Printf("planned %d %s bookmark(s) matching %s from %s\n", len(items), connector, mangaID, databasePath)
	} else {
		fmt.Printf("planned %d %s bookmarks from %s\n", len(items), connector, databasePath)
	}
	return nil
}

func applyPlan(ctx context.Context, store *model.Store, databasePath, planPath, reportPath, expectedConnector string, delay time.Duration) error {
	planBytes, currentPlan, err := readPlan(planPath, expectedConnector)
	if err != nil {
		return err
	}
	planHash := sha256.Sum256(planBytes)
	planDigest := hex.EncodeToString(planHash[:])
	currentReport, err := loadOrCreateReport(reportPath, currentPlan, planDigest)
	if err != nil {
		return err
	}
	currentReport.UpdatedAt = time.Now().UTC()
	if err := writeJSONAtomic(reportPath, currentReport); err != nil {
		return fmt.Errorf("write initial progress report: %w", err)
	}
	scanner := domain.NewScanner(store, "", false, ".cbz")
	updated, failed, skipped := 0, 0, 0
	for index, item := range currentPlan.Items {
		result := &currentReport.Items[index]
		if result.Status == "updated" || result.Status == "stale" {
			if result.Status == "updated" {
				updated++
			} else {
				skipped++
			}
			continue
		}
		bookmark, err := store.GetBookmark(ctx, item.Connector, item.MangaID)
		if err != nil {
			result.Status, result.Error, result.UpdatedAt = "failed", fmt.Sprintf("read bookmark: %v", err), time.Now().UTC()
			failed++
		} else if bookmark.Title != item.Title || !reflect.DeepEqual(bookmark.Tags, item.OldTags) {
			result.Status, result.Error, result.UpdatedAt = "stale", "bookmark title or tags changed after the plan was written", time.Now().UTC()
			skipped++
		} else {
			tags, refreshErr := scanner.RefreshBookmarkTags(ctx, bookmark)
			if refreshErr != nil {
				result.Status, result.Error, result.UpdatedAt = "failed", refreshErr.Error(), time.Now().UTC()
				failed++
			} else {
				current, readErr := store.GetBookmark(ctx, item.Connector, item.MangaID)
				if readErr != nil || !reflect.DeepEqual(current.Tags, tags) || current.Title != item.Title {
					result.Status, result.Error, result.UpdatedAt = "failed", "database verification failed after tag refresh", time.Now().UTC()
					if readErr != nil {
						result.Error = fmt.Sprintf("read refreshed bookmark: %v", readErr)
					}
					failed++
				} else {
					result.Status, result.Error, result.NewTags, result.UpdatedAt = "updated", "", append([]string(nil), current.Tags...), time.Now().UTC()
					updated++
				}
			}
		}
		currentReport.UpdatedAt = time.Now().UTC()
		if err := writeJSONAtomic(reportPath, currentReport); err != nil {
			return fmt.Errorf("write progress after %s: %w", item.Title, err)
		}
		fmt.Printf("%s: %s (%d tags)\n", result.Status, item.Title, len(result.NewTags))
		if index+1 < len(currentPlan.Items) && delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	fmt.Printf("tag refresh complete: %d updated, %d failed, %d skipped; database %s\n", updated, failed, skipped, databasePath)
	if failed > 0 {
		return fmt.Errorf("%d %s tag refreshes failed; see %s and rerun apply to retry failures", failed, currentPlan.Connector, reportPath)
	}
	return nil
}

func verifyReport(ctx context.Context, store *model.Store, planPath, reportPath, expectedConnector string) error {
	planBytes, currentPlan, err := readPlan(planPath, expectedConnector)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return fmt.Errorf("read refresh report: %w", err)
	}
	var currentReport report
	if err := json.Unmarshal(data, &currentReport); err != nil {
		return fmt.Errorf("decode refresh report: %w", err)
	}
	planHash := sha256.Sum256(planBytes)
	if currentReport.PlanSHA256 != hex.EncodeToString(planHash[:]) {
		return errors.New("refresh report hash does not match the plan")
	}
	if len(currentReport.Items) != len(currentPlan.Items) {
		return errors.New("refresh report item count does not match plan")
	}
	verified := 0
	for index, item := range currentPlan.Items {
		result := currentReport.Items[index]
		if result.Connector != item.Connector || result.MangaID != item.MangaID || result.Title != item.Title {
			return fmt.Errorf("refresh report identity mismatch at row %d", index+1)
		}
		if result.Status != "updated" {
			continue
		}
		bookmark, err := store.GetBookmark(ctx, item.Connector, item.MangaID)
		if err != nil {
			return fmt.Errorf("verify %s: %w", item.Title, err)
		}
		if bookmark.Title != item.Title || !reflect.DeepEqual(bookmark.Tags, result.NewTags) {
			return fmt.Errorf("stored title or tags do not match the verified report for %s", item.Title)
		}
		verified++
	}
	if verified != len(currentPlan.Items) {
		return fmt.Errorf("verified %d of %d planned bookmarks; inspect failed or stale rows in %s", verified, len(currentPlan.Items), reportPath)
	}
	fmt.Printf("verified %d %s bookmark tag records; titles unchanged\n", verified, currentPlan.Connector)
	return nil
}

func readPlan(path, expectedConnector string) ([]byte, plan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, plan{}, fmt.Errorf("read plan: %w", err)
	}
	var current plan
	if err := json.Unmarshal(data, &current); err != nil {
		return nil, plan{}, fmt.Errorf("decode plan: %w", err)
	}
	if err := validatePlan(current, expectedConnector); err != nil {
		return nil, plan{}, err
	}
	return data, current, nil
}

func validatePlan(current plan, expectedConnector string) error {
	if current.Version != 1 || strings.TrimSpace(current.Connector) == "" || (expectedConnector != "" && current.Connector != expectedConnector) {
		return errors.New("plan version or connector is not supported")
	}
	seen := make(map[string]struct{}, len(current.Items))
	for _, item := range current.Items {
		if item.Connector != current.Connector || strings.TrimSpace(item.MangaID) == "" || strings.TrimSpace(item.Title) == "" {
			return errors.New("plan contains an invalid bookmark identity")
		}
		if _, ok := seen[item.MangaID]; ok {
			return fmt.Errorf("plan contains duplicate bookmark %s", item.MangaID)
		}
		seen[item.MangaID] = struct{}{}
	}
	return nil
}

func loadOrCreateReport(path string, currentPlan plan, planHash string) (report, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		var existing report
		if err := json.Unmarshal(data, &existing); err != nil {
			return report{}, fmt.Errorf("decode existing report: %w", err)
		}
		if existing.Version != 1 || existing.PlanSHA256 != planHash || len(existing.Items) != len(currentPlan.Items) {
			return report{}, errors.New("existing report does not match the plan; preserve it and choose a new report path")
		}
		for index, item := range currentPlan.Items {
			result := existing.Items[index]
			if result.Connector != item.Connector || result.MangaID != item.MangaID || result.Title != item.Title {
				return report{}, errors.New("existing report identities do not match the plan")
			}
		}
		return existing, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return report{}, fmt.Errorf("read existing report: %w", err)
	}
	items := make([]reportItem, len(currentPlan.Items))
	for index, item := range currentPlan.Items {
		items[index] = reportItem{Connector: item.Connector, MangaID: item.MangaID, Title: item.Title, OldTags: append([]string(nil), item.OldTags...), Status: "pending"}
	}
	now := time.Now().UTC()
	return report{Version: 1, PlanSHA256: planHash, StartedAt: now, UpdatedAt: now, Items: items}, nil
}

func writeJSONAtomic(path string, value any) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON: %w", err)
	}
	file, err := os.CreateTemp(directory, ".refresh-bookmark-tags-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary output: %w", err)
	}
	temporaryPath := file.Name()
	defer os.Remove(temporaryPath)
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("publish JSON output: %w", err)
	}
	return nil
}

func userHome() string {
	path, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return path
}
