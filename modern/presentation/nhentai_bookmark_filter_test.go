package presentation

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestNHentaiOneShotFilterDoesNotNeedCachedChapterList(t *testing.T) {
	ctx := t.Context()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []model.Bookmark{
		{Connector: "nhentai", MangaID: "https://nhentai.net/g/801/", Title: "Saved one-shot"},
		{Connector: "nhentai", MangaID: "https://nhentai.net/g/802/", Title: "Not downloaded one-shot"},
	}
	if _, err := store.AddBookmarks(ctx, bookmarks); err != nil {
		t.Fatal(err)
	}

	downloadedKey := downloadUsageKey(bookmarks[0].Connector, bookmarks[0].MangaID)
	server := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, t.TempDir(), false, ".cbz"), t.TempDir(), "", t.TempDir())
	server.diskUsage = diskUsageCache{
		loadedAt: time.Now(),
		loaded: true,
		report: diskUsageReport{DownloadedReady: true},
		byTitle: map[string]model.DownloadedUsage{
			downloadedKey: {Chapters: 1, Pages: 18, PageCountedChapters: 1},
		},
		byChapter: map[string]map[string]struct{}{
			downloadedKey: {"legacy title lang en": {}},
		},
	}

	request := func(filter string) []model.Bookmark {
		t.Helper()
		response, err := server.App().Test(httptest.NewRequest("GET", "/api/bookmarks?connector=nhentai&downloaded="+filter, nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result struct {
			Items []model.Bookmark `json:"items"`
		}
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result.Items
	}

	fullyDownloaded := request("full")
	if len(fullyDownloaded) != 1 || fullyDownloaded[0].MangaID != bookmarks[0].MangaID || fullyDownloaded[0].KnownChapters != 1 || !fullyDownloaded[0].FullyDownloaded {
		t.Fatalf("fully downloaded one-shots = %+v; want the saved gallery shown as 1/1 without a cached chapter list", fullyDownloaded)
	}
	notDownloaded := request("none")
	if len(notDownloaded) != 1 || notDownloaded[0].MangaID != bookmarks[1].MangaID || notDownloaded[0].KnownChapters != 1 || notDownloaded[0].FullyDownloaded {
		t.Fatalf("not-downloaded one-shots = %+v; want the unsaved gallery shown as 0/1", notDownloaded)
	}
}
