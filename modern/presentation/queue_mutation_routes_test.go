package presentation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestSkipQueueRouteReturnsSkippedChapterState(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "Chapter 1", "en", "queued", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-2", "Chapter 2", "en", "error", "", "HTTP 502"); err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, root, false, ".cbz"), root, filepath.Join(root, "library.sqlite"), root).App()
	request := httptest.NewRequest(http.MethodPost, "/api/queue/skip", strings.NewReader(`{"connector":"fixture","mangaId":"alpha","chapterIds":["chapter-1","chapter-2"],"reason":"duplicate exists locally"}`))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/queue/skip returned %d", response.StatusCode)
	}
	var result struct {
		Skipped   int `json:"skipped"`
		Unchanged int `json:"unchanged"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Skipped != 2 || result.Unchanged != 0 {
		t.Fatalf("skip result = %+v; want queued and failed chapters skipped", result)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || states["chapter-1"].State != "skipped" || states["chapter-2"].State != "skipped" {
		t.Fatalf("saved queue states = %+v, %v; want chapter-1 and chapter-2 skipped", states, err)
	}
}
