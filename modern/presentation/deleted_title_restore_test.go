package presentation

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRestoreDeletedBookmarkEndpoint(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := model.Open(filepath.Join(dataDir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "mangak", MangaID: "https://mangak.io/titles/abc12345-test", Title: "Test Manga"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RemoveBookmarkWithReason(ctx, bookmark.Connector, bookmark.MangaID, "temporary source probe"); err != nil {
		t.Fatal(err)
	}

	library := domain.NewLibrary(store, filepath.Join(dataDir, "missing-bookmarks.json"))
	scanner := domain.NewScanner(store, filepath.Join(dataDir, "downloads"), false, "{manga}/{chapter}")
	app := New(store, library, scanner, dataDir, filepath.Join(dataDir, "library.sqlite"), filepath.Join(dataDir, "downloads")).App()
	reason := "User confirmed eligibility; restore mistaken probe deletion"
	body := `{"connector":"mangak","mangaId":"https://mangak.io/titles/abc12345-test","reason":"` + reason + `"}`
	request := httptest.NewRequest("POST", "/api/bookmarks/restore-deleted", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("POST /api/bookmarks/restore-deleted status = %d", response.StatusCode)
	}
	var result struct {
		Restored bool           `json:"restored"`
		Bookmark model.Bookmark `json:"bookmark"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if !result.Restored || result.Bookmark.Connector != bookmark.Connector || result.Bookmark.MangaID != bookmark.MangaID || result.Bookmark.Title != bookmark.Title {
		t.Fatalf("restore response = %+v; want restored original bookmark", result)
	}

	invalid := httptest.NewRequest("POST", "/api/bookmarks/restore-deleted", strings.NewReader(`{"connector":"mangak","mangaId":"https://mangak.io/titles/abc12345-test"}`))
	invalid.Header.Set("Content-Type", "application/json")
	invalidResponse, err := app.Test(invalid)
	if err != nil {
		t.Fatal(err)
	}
	defer invalidResponse.Body.Close()
	if invalidResponse.StatusCode != 400 {
		t.Fatalf("restore without an audit reason status = %d; want 400", invalidResponse.StatusCode)
	}
}
