package presentation

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestStatusBookmarkSearchAndScanRequest(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Unknown","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	library := domain.NewLibrary(store, "legacy.json")
	scanner := domain.NewScanner(store, t.TempDir(), false, ".cbz")
	app := New(store, library, scanner, t.TempDir(), filepath.Join(t.TempDir(), "library.sqlite"), t.TempDir()).App()
	if err := store.SaveChapter(ctx, "fixture", "alpha", "chapter-1", "Needle Chapter 1", "en", "downloading", "", ""); err != nil {
		t.Fatal(err)
	}

	statusResponse, err := app.Test(httptest.NewRequest("GET", "/api/status", nil))
	if err != nil {
		t.Fatal(err)
	}
	if statusResponse.StatusCode != 200 {
		t.Fatalf("status response = %d", statusResponse.StatusCode)
	}
	var status map[string]any
	if err := json.NewDecoder(statusResponse.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if status["scannerAvailable"] != false {
		t.Fatalf("scannerAvailable = %v for a bookmark with no installed adapter", status["scannerAvailable"])
	}
	download, ok := status["download"].(map[string]any)
	if !ok || download["active"] != true || download["chapterTitle"] != "Needle Chapter 1" {
		t.Fatalf("active download summary = %v, want the persisted chapter title", status["download"])
	}
	coverage, ok := status["scannerCoverage"].(map[string]any)
	if !ok || coverage["unsupported"] != float64(1) {
		t.Fatalf("scanner coverage = %v, want one unsupported bookmark", status["scannerCoverage"])
	}
	unsupportedSources, ok := coverage["unsupportedSources"].([]any)
	if !ok || len(unsupportedSources) != 1 {
		t.Fatalf("unsupported source list = %v, want the fixture connector", coverage["unsupportedSources"])
	}

	bookmarkResponse, err := app.Test(httptest.NewRequest("GET", "/api/bookmarks?q=Alpha", nil))
	if err != nil {
		t.Fatal(err)
	}
	if bookmarkResponse.StatusCode != 200 {
		t.Fatalf("bookmark response = %d", bookmarkResponse.StatusCode)
	}
	var result struct {
		Total int `json:"total"`
	}
	if err := json.NewDecoder(bookmarkResponse.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 {
		t.Fatalf("search total = %d, want one", result.Total)
	}
	queueResponse, err := app.Test(httptest.NewRequest("GET", "/api/queue?q=needle", nil))
	if err != nil {
		t.Fatal(err)
	}
	if queueResponse.StatusCode != 200 {
		t.Fatalf("queue response = %d", queueResponse.StatusCode)
	}
	var queueResult struct {
		Items []model.ChapterQueueItem `json:"items"`
		Total int                      `json:"total"`
	}
	if err := json.NewDecoder(queueResponse.Body).Decode(&queueResult); err != nil {
		t.Fatal(err)
	}
	if queueResult.Total != 1 || len(queueResult.Items) != 1 || queueResult.Items[0].Title != "Needle Chapter 1" {
		t.Fatalf("queue search = %+v, want the active chapter matching Needle", queueResult)
	}
	databaseUsageResponse, err := app.Test(httptest.NewRequest("GET", "/api/database/usage", nil))
	if err != nil {
		t.Fatal(err)
	}
	if databaseUsageResponse.StatusCode != 200 {
		t.Fatalf("database usage response = %d", databaseUsageResponse.StatusCode)
	}
	var databaseUsage model.DatabaseUsage
	if err := json.NewDecoder(databaseUsageResponse.Body).Decode(&databaseUsage); err != nil {
		t.Fatal(err)
	}
	if databaseUsage.DatabaseBytes <= 0 || len(databaseUsage.Tables) == 0 {
		t.Fatalf("database usage response = %+v, want database and table metrics", databaseUsage)
	}

	scanResponse, err := app.Test(httptest.NewRequest("POST", "/api/scan", nil))
	if err != nil {
		t.Fatal(err)
	}
	if scanResponse.StatusCode != 200 {
		t.Fatalf("scan response = %d", scanResponse.StatusCode)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		scan, err := store.ScanStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if scan.State == "complete" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("background scan did not reach complete state")
}

func TestSettingsExposeIndependentRateLimitSkipWindow(t *testing.T) {
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scanner := domain.NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.SetConnectorRetryDelay(336 * time.Hour)
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), filepath.Join(t.TempDir(), "library.sqlite"), t.TempDir()).App()

	getSettings := func() struct {
		ConnectorRetryHours int `json:"connectorRetryHours"`
		RateLimitSkipHours  int `json:"rateLimitSkipHours"`
	} {
		t.Helper()
		response, err := app.Test(httptest.NewRequest("GET", "/api/settings", nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("settings response = %d", response.StatusCode)
		}
		var settings struct {
			ConnectorRetryHours int `json:"connectorRetryHours"`
			RateLimitSkipHours  int `json:"rateLimitSkipHours"`
		}
		if err := json.NewDecoder(response.Body).Decode(&settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	settings := getSettings()
	if settings.ConnectorRetryHours != 336 || settings.RateLimitSkipHours != 24 {
		t.Fatalf("default settings = %+v, want retry 336h and rate-limit skip 24h", settings)
	}

	updateRequest := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"rateLimitSkipHours":6}`))
	updateRequest.Header.Set("Content-Type", "application/json")
	response, err := app.Test(updateRequest)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("rate-limit settings update = %d", response.StatusCode)
	}
	_ = response.Body.Close()
	settings = getSettings()
	if settings.ConnectorRetryHours != 336 || settings.RateLimitSkipHours != 6 || scanner.RateLimitSkipDelay() != 6*time.Hour {
		t.Fatalf("saved settings = %+v, scanner delay = %s; connector retry must remain 336h", settings, scanner.RateLimitSkipDelay())
	}
	if scanner.ConnectorRetryDelay() != 336*time.Hour {
		t.Fatalf("connector retry delay changed to %s", scanner.ConnectorRetryDelay())
	}

	updateRequest = httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"rateLimitSkipHours":8761}`))
	updateRequest.Header.Set("Content-Type", "application/json")
	response, err = app.Test(updateRequest)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 400 {
		t.Fatalf("out-of-range rate-limit setting response = %d, want 400", response.StatusCode)
	}
	_ = response.Body.Close()
	if got := getSettings().RateLimitSkipHours; got != 6 {
		t.Fatalf("invalid setting changed stored rate-limit window to %d hours", got)
	}
}
