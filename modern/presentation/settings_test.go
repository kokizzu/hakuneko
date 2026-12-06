package presentation

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestSettingsAPIReadsAndUpdatesConnectorRetryDelay(t *testing.T) {
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scanner := domain.NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), filepath.Join(root, "library.sqlite"), filepath.Join(root, "downloads")).App()

	get := func() int {
		t.Helper()
		response, err := app.Test(httptest.NewRequest("GET", "/api/settings", nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("settings GET status = %d", response.StatusCode)
		}
		var result struct {
			ConnectorRetryHours int `json:"connectorRetryHours"`
		}
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result.ConnectorRetryHours
	}
	if got := get(); got != 14*24 {
		t.Fatalf("initial retry delay = %d hours, want 336", got)
	}
	update := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"connectorRetryHours":24}`))
	update.Header.Set("Content-Type", "application/json")
	response, err := app.Test(update)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("settings PUT status = %d", response.StatusCode)
	}
	if got := get(); got != 24 {
		t.Fatalf("saved retry delay = %d hours, want 24", got)
	}
	if got := scanner.ConnectorRetryDelay(); got != 24*time.Hour {
		t.Fatalf("live scanner retry delay = %s, want 24h", got)
	}
	update = httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"connectorRetryHours":8761}`))
	update.Header.Set("Content-Type", "application/json")
	response, err = app.Test(update)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 400 {
		t.Fatalf("out-of-range settings PUT status = %d, want 400", response.StatusCode)
	}
	if got := get(); got != 24 {
		t.Fatalf("retry delay after invalid update = %d hours, want 24", got)
	}
}

func TestSettingsAPIReadsAndUpdatesConcurrentDownloadLimit(t *testing.T) {
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scanner := domain.NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, "legacy.json"), scanner, t.TempDir(), filepath.Join(root, "library.sqlite"), filepath.Join(root, "downloads")).App()
	get := func() int {
		t.Helper()
		response, err := app.Test(httptest.NewRequest("GET", "/api/settings", nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("settings GET status = %d", response.StatusCode)
		}
		var result struct {
			MaxConcurrentDownloads int `json:"maxConcurrentDownloads"`
		}
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result.MaxConcurrentDownloads
	}
	if got := get(); got != 16 {
		t.Fatalf("default concurrent downloads = %d, want 16", got)
	}
	update := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"maxConcurrentDownloads":2}`))
	update.Header.Set("Content-Type", "application/json")
	response, err := app.Test(update)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("settings PUT status = %d, want 200", response.StatusCode)
	}
	if got := get(); got != 2 || scanner.MaxConcurrentDownloads() != 2 {
		t.Fatalf("saved concurrent downloads = %d, scanner limit = %d; want 2", got, scanner.MaxConcurrentDownloads())
	}
	for _, invalid := range []int{0, 17} {
		update = httptest.NewRequest("PUT", "/api/settings", strings.NewReader(fmt.Sprintf(`{"maxConcurrentDownloads":%d}`, invalid)))
		update.Header.Set("Content-Type", "application/json")
		response, err = app.Test(update)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 400 || get() != 2 {
			t.Fatalf("invalid concurrency %d returned %d; saved setting is %d, want 400 and 2", invalid, response.StatusCode, get())
		}
	}
}
