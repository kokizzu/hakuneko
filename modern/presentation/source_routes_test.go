package presentation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestSourceDirectoryAndMangaURLImportEndpoints(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := model.Open(filepath.Join(dataDir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	library := domain.NewLibrary(store, filepath.Join(dataDir, "missing-bookmarks.json"))
	scanner := domain.NewScanner(store, filepath.Join(dataDir, "downloads"), false, "{manga}/{chapter}")
	app := New(store, library, scanner, dataDir, filepath.Join(dataDir, "library.sqlite"), filepath.Join(dataDir, "downloads")).App()

	sourcesResponse, err := app.Test(httptest.NewRequest("GET", "/api/sources", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer sourcesResponse.Body.Close()
	if sourcesResponse.StatusCode != 200 {
		t.Fatalf("GET /api/sources status = %d", sourcesResponse.StatusCode)
	}
	var sources struct {
		Items []domain.SourceDescriptor `json:"items"`
	}
	if err := json.NewDecoder(sourcesResponse.Body).Decode(&sources); err != nil {
		t.Fatal(err)
	}
	var foundMangaDex, foundIndonesian bool
	for _, source := range sources.Items {
		if source.ID == "mangadex" && source.URL == "https://mangadex.org" {
			foundMangaDex = true
		}
		if source.ID == "komiku" && source.Language == "id" {
			foundIndonesian = true
		}
	}
	if !foundMangaDex || !foundIndonesian {
		t.Fatalf("source directory missing expected MangaDex/Indonesian entries: %+v", sources.Items)
	}

	body := `{"text":"https://unknown.example/title/a"}`
	importRequest := httptest.NewRequest("POST", "/api/bookmarks/import-urls", strings.NewReader(body))
	importRequest.Header.Set("Content-Type", "application/json")
	importResponse, err := app.Test(importRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer importResponse.Body.Close()
	if importResponse.StatusCode != 200 {
		t.Fatalf("POST /api/bookmarks/import-urls status = %d", importResponse.StatusCode)
	}
	var report struct {
		Requested  int                     `json:"requested"`
		Recognized int                     `json:"recognized"`
		Added      int                     `json:"added"`
		Invalid    []mangaURLImportFailure `json:"invalid"`
	}
	if err := json.NewDecoder(importResponse.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	if report.Requested != 1 || report.Recognized != 0 || report.Added != 0 || len(report.Invalid) != 1 {
		t.Fatalf("invalid URL import report = %+v", report)
	}

	catalogResponse, err := app.Test(httptest.NewRequest("GET", "/api/catalog?connector=mangadex&q=sample", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer catalogResponse.Body.Close()
	if catalogResponse.StatusCode != 200 {
		t.Fatalf("GET /api/catalog status = %d", catalogResponse.StatusCode)
	}
	var catalog struct {
		Items    []model.CachedManga `json:"items"`
		Total    int                 `json:"total"`
		SyncedAt string              `json:"syncedAt"`
	}
	if err := json.NewDecoder(catalogResponse.Body).Decode(&catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Items) != 0 || catalog.Total != 0 || catalog.SyncedAt != "" {
		t.Fatalf("unsynced catalog response = %+v", catalog)
	}

	syncBody := `{"connector":"mangafire","query":"sample"}`
	syncRequest := httptest.NewRequest("POST", "/api/catalog/sync", strings.NewReader(syncBody))
	syncRequest.Header.Set("Content-Type", "application/json")
	syncResponse, err := app.Test(syncRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer syncResponse.Body.Close()
	if syncResponse.StatusCode != 400 {
		t.Fatalf("POST /api/catalog/sync for unsupported search source status = %d", syncResponse.StatusCode)
	}

	if _, _, err := store.ListBookmarks(ctx, "", "", 10, 0); err != nil {
		t.Fatal(err)
	}
}

func TestMangaURLImportAcceptsLargeBookmarkBatchWithoutStartingAScan(t *testing.T) {
	dataDir := t.TempDir()
	store, err := model.Open(filepath.Join(dataDir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scanner := domain.NewScanner(store, filepath.Join(dataDir, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, filepath.Join(dataDir, "missing-bookmarks.json")), scanner, dataDir, "", "").App()

	urls := make([]string, 120)
	for index := range urls {
		urls[index] = fmt.Sprintf("https://nhentai.net/g/%d/", 500000+index)
	}
	body, err := json.Marshal(map[string]any{"text": strings.Join(urls, "\n"), "scan": false})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/api/bookmarks/import-urls", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("import status = %d", response.StatusCode)
	}
	var report struct {
		Requested   int  `json:"requested"`
		Recognized  int  `json:"recognized"`
		Added       int  `json:"added"`
		ScanStarted bool `json:"scanStarted"`
	}
	if err := json.NewDecoder(response.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	if report.Requested != len(urls) || report.Recognized != len(urls) || report.Added != len(urls) || report.ScanStarted {
		t.Fatalf("large import report = %+v", report)
	}
}

func TestMangaHereURLImportDeduplicatesAbsoluteAndRelativeAliases(t *testing.T) {
	dataDir := t.TempDir()
	store, err := model.Open(filepath.Join(dataDir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scanner := domain.NewScanner(store, filepath.Join(dataDir, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, filepath.Join(dataDir, "missing-bookmarks.json")), scanner, dataDir, "", "").App()
	if added, err := store.AddBookmarks(context.Background(), []model.Bookmark{{
		Connector: "mangahere", ConnectorName: "MangaHere", MangaID: "/manga/ikitemasu_ka_honda_kun/", Title: "Ikitemasu ka? Honda-kun",
	}}); err != nil || added != 1 {
		t.Fatalf("insert existing relative-ID MangaHere bookmark = %d, %v", added, err)
	}

	body := `{"text":"https://www.mangahere.cc/manga/ikitemasu_ka_honda_kun/ https://mangahere.cc/manga/ikitemasu_ka_honda_kun/?utm_source=catalog","scan":false}`
	request := httptest.NewRequest("POST", "/api/bookmarks/import-urls", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("import status = %d", response.StatusCode)
	}
	var report struct {
		Requested   int  `json:"requested"`
		Recognized  int  `json:"recognized"`
		Added       int  `json:"added"`
		Skipped     int  `json:"skipped"`
		ScanStarted bool `json:"scanStarted"`
	}
	if err := json.NewDecoder(response.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	if report.Requested != 2 || report.Recognized != 2 || report.Added != 0 || report.Skipped != 2 || report.ScanStarted {
		t.Fatalf("duplicate MangaHere import report = %+v", report)
	}
	_, total, err := store.ListBookmarks(context.Background(), "", "mangahere", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("MangaHere bookmark count = %d; want one canonical bookmark", total)
	}
}
