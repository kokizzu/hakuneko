package presentation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaDotEpisodeChapterAliasIsSourceAndLanguageScoped(t *testing.T) {
	chapter := model.DownloadedChapter{Connector: "mangadot", MangaID: "manga", TitleKey: domain.ChapterTitleKey("Chapter 1", "en"), Title: "Chapter 1"}
	local := map[string]model.DownloadedChapter{chapter.TitleKey: chapter}
	if _, found := downloadedMangaChapterForTitle("fixture", "Episode 1", "en", local); found {
		t.Fatal("non-MangaDot connector must not merge episode and chapter labels")
	}
	if _, found := downloadedMangaChapterForTitle("mangadot", "Episode 2", "en", local); found {
		t.Fatal("different chapter numbers must remain separate")
	}
	if _, found := downloadedMangaChapterForTitle("mangadot", "Episode 1", "id", local); found {
		t.Fatal("different languages must remain separate")
	}
	if got, found := downloadedMangaChapterForTitle("mangadot", "Episode 1", "en", local); !found || got.TitleKey != chapter.TitleKey {
		t.Fatalf("same-source, same-language alias = %+v found=%v; want the matching local chapter", got, found)
	}
}

func TestMangaDotCachedEpisodeAliasesDownloadedChapterWithoutLosingReaderKey(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "mangadot", ConnectorName: "MangaDot", MangaID: "https://mangadot.net/manga/80668", Title: "Conception Colosseum!"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloadDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, number := range []string{"1", "2"} {
		downloadedTitle := "Chapter " + number
		downloadedKey := domain.ChapterTitleKey(downloadedTitle, "en")
		archivePath := filepath.Join(downloadDir, downloadedTitle+".cbz")
		if err := writeTestCBZ(archivePath, []string{"001.jpg", "002.webp"}); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
			Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: downloadedKey, Title: downloadedTitle, Path: archivePath, PageCount: 2,
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.SetChapterReadState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-"+number, downloadedKey, downloadedTitle, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []model.CachedChapter{
		{ID: "episode-1", Title: "Episode 1", Language: "en"},
		{ID: "episode-2", Title: "Episode 2", Language: "en"},
	}); err != nil {
		t.Fatal(err)
	}

	app := New(store, domain.NewLibrary(store, ""), domain.NewScanner(store, downloadDir, false, ".cbz"), t.TempDir(), filepath.Join(root, "library.sqlite"), downloadDir).App()
	request := httptest.NewRequest(http.MethodGet, "/api/manga/chapters?connector=mangadot&mangaId="+url.QueryEscape(bookmark.MangaID)+"&cached=1", nil)
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("chapter list status = %d", response.StatusCode)
	}
	defer response.Body.Close()
	var result struct {
		Total           int `json:"total"`
		DownloadedCount int `json:"downloadedCount"`
		DownloadedPages int `json:"downloadedPageCount"`
		Chapters        []struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			TitleKey   string `json:"titleKey"`
			Connector  string `json:"connector"`
			MangaID    string `json:"mangaId"`
			Downloaded bool   `json:"downloaded"`
			Read       bool   `json:"read"`
			PageCount  int    `json:"pageCount"`
		} `json:"chapters"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 2 || result.DownloadedCount != 2 || result.DownloadedPages != 4 || len(result.Chapters) != 2 {
		t.Fatalf("chapter totals = %d total, %d downloaded, %d pages; rows=%+v; want two merged chapters and four pages", result.Total, result.DownloadedCount, result.DownloadedPages, result.Chapters)
	}
	for index, chapter := range result.Chapters {
		number := strconv.Itoa(index + 1)
		wantTitle := "Episode " + number
		wantKey := domain.ChapterTitleKey("Chapter "+number, "en")
		if chapter.ID != "episode-"+number || chapter.Title != wantTitle || chapter.TitleKey != wantKey || chapter.Connector != bookmark.Connector || chapter.MangaID != bookmark.MangaID || !chapter.Downloaded || !chapter.Read || chapter.PageCount != 2 {
			t.Fatalf("merged chapter %s = %+v; want current source title with the existing archive and read marker", number, chapter)
		}
		readerURL := "/api/reader/pages?connector=" + url.QueryEscape(bookmark.Connector) + "&mangaId=" + url.QueryEscape(bookmark.MangaID) + "&titleKey=" + url.QueryEscape(chapter.TitleKey)
		readerResponse, err := app.Test(httptest.NewRequest(http.MethodGet, readerURL, nil))
		if err != nil {
			t.Fatal(err)
		}
		if readerResponse.StatusCode != http.StatusOK {
			_ = readerResponse.Body.Close()
			t.Fatalf("reader pages for merged chapter %s returned %d; title key must still resolve the local archive", number, readerResponse.StatusCode)
		}
		_ = readerResponse.Body.Close()
	}
}
