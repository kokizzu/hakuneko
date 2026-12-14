package presentation

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestMangaRatingRefreshAPIResolvesDuplicateTitlesOnceAndSkipsRatedTitles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{
		{Connector: "one", MangaID: "id-1", Title: "First Manga EN"},
		{Connector: "two", MangaID: "id-2", Title: "First Manga EN"},
	}); err != nil {
		t.Fatal(err)
	}
	catalogCSV := ratingCatalogCSV(t, []string{"1", "The First Manga", `{"en":"First Manga EN","ja":"第一漫画","synonyms":["Romaji First"]}`, "white", `[{"id":1,"name":"Action"}]`, "manga"})
	rankingsCSV := ratingRankingCSV(t, []string{"1", "The First Manga", "8.5", "1", "1", "1000", "875"})
	var catalogRequests, rankingRequests atomic.Int32
	dataServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/catalog":
			catalogRequests.Add(1)
			w.Header().Set("ETag", `"catalog-v1"`)
			_, _ = w.Write(catalogCSV)
		case "/rankings":
			rankingRequests.Add(1)
			w.Header().Set("ETag", `"rankings-v1"`)
			_, _ = w.Write(rankingsCSV)
		default:
			http.NotFound(w, request)
		}
	}))
	defer dataServer.Close()
	server := newRatingTestServer(t, root, store)
	server.ratingCatalogURL = dataServer.URL + "/catalog"
	server.ratingRankingURL = dataServer.URL + "/rankings"
	server.ratingHTTP = dataServer.Client()
	app := server.App()

	response, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/manga-ratings/refresh", nil))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusAccepted {
		_ = response.Body.Close()
		t.Fatalf("POST refresh status = %d", response.StatusCode)
	}
	_ = response.Body.Close()
	state := waitForMangaRatingState(t, app)
	if state.State != "complete" || state.Total != 1 || state.Matched != 1 || state.Unmatched != 0 || state.Failed != 0 {
		t.Fatalf("refresh state = %+v; want one title matched", state)
	}
	if catalogRequests.Load() != 1 || rankingRequests.Load() != 1 {
		t.Fatalf("dataset requests = catalog %d, rankings %d; duplicate bookmarks should share one pair", catalogRequests.Load(), rankingRequests.Load())
	}
	bookmarks, count, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil || count != 2 || len(bookmarks) != 2 {
		t.Fatalf("ListBookmarks() count=%d rows=%d err=%v", count, len(bookmarks), err)
	}
	for _, bookmark := range bookmarks {
		if bookmark.Rating == nil || *bookmark.Rating != 8.5 || bookmark.RatingCount == nil || *bookmark.RatingCount != 875 || bookmark.RatingMALID != "1" || bookmark.RatingSourceURL != "https://myanimelist.net/manga/1" {
			t.Errorf("resolved bookmark = %+v; want MAL score on both duplicate titles", bookmark)
		}
	}

	server.refreshMALRatings(ctx, mustRatingTargets(t, store), model.MangaRatingRefreshState{State: "running", StartedAt: time.Now().UTC()})
	state, err = store.MangaRatingRefreshStatus(ctx)
	if err != nil || state.State != "complete" || state.Total != 0 {
		t.Fatalf("refresh with complete ratings = %+v err=%v; want no missing titles", state, err)
	}
	if catalogRequests.Load() != 1 || rankingRequests.Load() != 1 {
		t.Fatalf("refresh recontacted datasets without missing titles: catalog %d rankings %d", catalogRequests.Load(), rankingRequests.Load())
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "new-source", MangaID: "new-id", Title: "Romaji First"}}); err != nil {
		t.Fatal(err)
	}
	server.refreshMALRatings(ctx, mustRatingTargets(t, store), model.MangaRatingRefreshState{State: "running", StartedAt: time.Now().UTC()})
	state, err = store.MangaRatingRefreshStatus(ctx)
	if err != nil || state.State != "complete" || state.Total != 1 || state.Matched != 1 {
		t.Fatalf("refresh for a new title = %+v err=%v; want one local-cache match", state, err)
	}
	bookmarks, _, err = store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, bookmark := range bookmarks {
		if bookmark.MangaID == "new-id" && (bookmark.Rating == nil || *bookmark.Rating != 8.5 || bookmark.RatingMALID != "1") {
			t.Errorf("new title did not resolve from cached datasets: %+v", bookmark)
		}
	}
	if catalogRequests.Load() != 1 || rankingRequests.Load() != 1 {
		t.Fatalf("new title caused dataset re-download despite complete local cache: catalog %d rankings %d", catalogRequests.Load(), rankingRequests.Load())
	}
}

func TestMangaRatingRefreshUsesCompressedCacheOfflineAndRetainsPartialRatings(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{
		{Connector: "fixture", MangaID: "partial", Title: "Unmatched Verified Title"},
		{Connector: "fixture", MangaID: "new", Title: "Unknown Title"},
	}); err != nil {
		t.Fatal(err)
	}
	manualScore := 9.11
	now := time.Now().UTC()
	if err := store.UpsertMangaRatings(ctx, []model.MangaRating{{Connector: "fixture", MangaID: "partial", Rating: &manualScore, MatchedTitle: "Verified Partial", MatchStatus: "Verified alias", SourceURL: "https://example.com/source", UpdatedAt: now}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMangaRatingDataset(ctx, model.MALCatalogDataset, `"cached-catalog"`, "", ratingCatalogCSV(t, []string{"1", "The First Manga", `{"en":"First Manga EN"}`, "white", "[]", "manga"}), now); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMangaRatingDataset(ctx, model.MALRankingDataset, `"cached-rankings"`, "", ratingRankingCSV(t, []string{"1", "The First Manga", "8.5", "1", "1", "1000", "875"}), now); err != nil {
		t.Fatal(err)
	}
	server := newRatingTestServer(t, root, store)
	var unexpectedRequests atomic.Int32
	server.ratingHTTP = &http.Client{Timeout: time.Second, Transport: failingRatingRoundTripper{requests: &unexpectedRequests}}
	server.ratingCatalogURL = "https://ratings.invalid/catalog"
	server.ratingRankingURL = "https://ratings.invalid/rankings"
	server.refreshMALRatings(ctx, mustRatingTargets(t, store), model.MangaRatingRefreshState{State: "running", StartedAt: now, Total: 2})
	state, err := store.MangaRatingRefreshStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.State != "complete" || state.Matched != 0 || state.Unmatched != 2 || state.Failed != 0 {
		t.Fatalf("offline refresh state = %+v; want two cached unmatched results without network failures", state)
	}
	if unexpectedRequests.Load() != 0 {
		t.Fatalf("refresh made %d HTTP requests despite both datasets being cached", unexpectedRequests.Load())
	}
	bookmarks, _, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, bookmark := range bookmarks {
		if bookmark.MangaID == "partial" && (bookmark.Rating == nil || *bookmark.Rating != manualScore || bookmark.RatingMatchedTitle != "Verified Partial" || !strings.Contains(bookmark.RatingMatchStatus, "no exact MAL")) {
			t.Errorf("existing verified partial rating changed offline: %+v", bookmark)
		}
	}
	server.refreshMALRatings(ctx, mustRatingTargets(t, store), model.MangaRatingRefreshState{State: "running", StartedAt: now})
	state, err = store.MangaRatingRefreshStatus(ctx)
	if err != nil || state.State != "complete" || state.Total != 0 || unexpectedRequests.Load() != 0 {
		t.Fatalf("repeat refresh of cached unmatched titles = %+v err=%v requests=%d; want no repeated lookup", state, err, unexpectedRequests.Load())
	}
}

func TestMangaRatingRefreshRejectsInvalidDatasetWithoutChangingRatings(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{
		{Connector: "fixture", MangaID: "rated", Title: "Previously Rated"},
		{Connector: "fixture", MangaID: "new", Title: "First Manga EN"},
	}); err != nil {
		t.Fatal(err)
	}
	oldScore := 7.2
	if err := store.UpsertMangaRatings(ctx, []model.MangaRating{{Connector: "fixture", MangaID: "rated", Rating: &oldScore, MatchedTitle: "Previously verified", MALID: "99", SourceURL: "https://myanimelist.net/manga/99", MatchStatus: "Exact title/alias match"}}); err != nil {
		t.Fatal(err)
	}
	dataServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "catalog") {
			_, _ = w.Write([]byte("not,a,valid,catalog\n"))
			return
		}
		_, _ = w.Write(ratingRankingCSV(t, []string{"1", "The First Manga", "8.5", "1", "1", "1000", "875"}))
	}))
	defer dataServer.Close()
	server := newRatingTestServer(t, root, store)
	server.ratingCatalogURL = dataServer.URL + "/catalog"
	server.ratingRankingURL = dataServer.URL + "/rankings"
	server.ratingHTTP = dataServer.Client()
	server.refreshMALRatings(ctx, mustRatingTargets(t, store), model.MangaRatingRefreshState{State: "running", StartedAt: time.Now().UTC(), Total: 1})
	state, err := store.MangaRatingRefreshStatus(ctx)
	if err != nil || state.State != "failed" {
		t.Fatalf("invalid schema state = %+v err=%v; want failed", state, err)
	}
	bookmarks, _, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil || len(bookmarks) != 2 {
		t.Fatalf("bookmarks = %+v err=%v", bookmarks, err)
	}
	for _, bookmark := range bookmarks {
		if bookmark.MangaID == "rated" && (bookmark.Rating == nil || *bookmark.Rating != oldScore) {
			t.Errorf("invalid dataset changed existing rating: %+v", bookmark)
		}
		if bookmark.MangaID == "new" && bookmark.Rating != nil {
			t.Errorf("invalid dataset assigned a rating: %+v", bookmark)
		}
	}
}

func TestNewMarksPersistedRatingRefreshInterruptedByRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	started := time.Now().UTC().Add(-time.Minute)
	if err := store.SetMangaRatingRefreshState(ctx, model.MangaRatingRefreshState{State: "running", StartedAt: started, Total: 4, Matched: 1}); err != nil {
		t.Fatal(err)
	}
	_ = newRatingTestServer(t, root, store)
	state, err := store.MangaRatingRefreshStatus(ctx)
	if err != nil || state.State != "failed" || state.Failed != 1 || !strings.Contains(state.LastError, "interrupted by application restart") {
		t.Fatalf("refresh state after restart = %+v err=%v; want explicit interrupted status", state, err)
	}
}

type failingRatingRoundTripper struct {
	requests *atomic.Int32
}

func (transport failingRatingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	if transport.requests != nil {
		transport.requests.Add(1)
	}
	return nil, errors.New("offline fixture")
}

func newRatingTestServer(t *testing.T, root string, store *model.Store) *Server {
	t.Helper()
	scanner := domain.NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	return New(store, domain.NewLibrary(store, filepath.Join(root, "bookmarks.json")), scanner, root, filepath.Join(root, "library.sqlite"), filepath.Join(root, "downloads"))
}

func mustRatingTargets(t *testing.T, store *model.Store) []model.MangaRatingTarget {
	t.Helper()
	targets, err := store.ListMangaRatingTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return targets
}

func waitForMangaRatingState(t *testing.T, app *fiber.App) model.MangaRatingRefreshState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		response, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/manga-ratings/status", nil))
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Refresh model.MangaRatingRefreshState `json:"refresh"`
		}
		decodeErr := json.NewDecoder(response.Body).Decode(&payload)
		_ = response.Body.Close()
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		if payload.Refresh.State != "running" {
			return payload.Refresh
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("rating refresh did not finish within five seconds")
	return model.MangaRatingRefreshState{}
}

func ratingCatalogCSV(t *testing.T, rows ...[]string) []byte {
	t.Helper()
	return ratingCSV(t, append([][]string{{"id", "title", "alternative_titles", "nsfw", "genres", "media_type"}}, rows...)...)
}

func ratingRankingCSV(t *testing.T, rows ...[]string) []byte {
	t.Helper()
	return ratingCSV(t, append([][]string{{"id", "title", "mean", "rank", "popularity", "num_list_users", "num_scoring_users"}}, rows...)...)
}

func ratingCSV(t *testing.T, rows ...[]string) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := csv.NewWriter(&output)
	for _, row := range rows {
		if err := writer.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
