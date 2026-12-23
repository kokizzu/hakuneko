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

func TestBookmarkViewGroupsExactTitlesAndKeepsEverySourceSelectable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_, err = store.AddBookmarks(ctx, []model.Bookmark{
		{Connector: "older", ConnectorName: "Older Source", MangaID: "old-id", Title: "  Café Arc ", Tags: []string{"Action"}},
		{Connector: "newer", ConnectorName: "Newer Source", MangaID: "new-id", Title: "CAFE\u0301 Arc", Tags: []string{"Fantasy"}},
		{Connector: "other", MangaID: "other-id", Title: "Cafe-Arc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "older", "old-id", []model.CachedChapter{{ID: "old-9", Title: "Chapter 9", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "newer", "new-id", []model.CachedChapter{{ID: "new-10", Title: "Chapter 10", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, "legacy.json"), domain.NewScanner(store, root, false, ".cbz"), root, filepath.Join(root, "library.sqlite"), root).App()
	request := func(path string) struct {
		Items []model.Bookmark `json:"items"`
		Total int              `json:"total"`
	} {
		t.Helper()
		response, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d", path, response.StatusCode)
		}
		var result struct {
			Items []model.Bookmark `json:"items"`
			Total int              `json:"total"`
		}
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}

	result := request("/api/bookmarks?limit=50")
	if result.Total != 2 || len(result.Items) != 2 {
		t.Fatalf("canonical bookmark rows = %d total/%d returned; want two exact-title groups", result.Total, len(result.Items))
	}
	var grouped model.Bookmark
	for _, item := range result.Items {
		if len(item.Sources) == 2 {
			grouped = item
		}
	}
	if grouped.CanonicalTitleID == "" || grouped.DirectoryName == "" || grouped.Title != "CAFE\u0301 Arc" {
		t.Fatalf("canonical bookmark = %+v; want stable ID, title directory, and primary source title", grouped)
	}
	if grouped.Connector != "newer" || grouped.MangaID != "new-id" {
		t.Fatalf("main source = %s/%s; want source with latest natural chapter 10", grouped.Connector, grouped.MangaID)
	}
	if len(grouped.Sources) != 2 || !grouped.Sources[0].IsPrimary || grouped.Sources[1].IsPrimary {
		t.Fatalf("sources = %+v; want primary first and older source retained as alternate", grouped.Sources)
	}
	if len(grouped.Tags) != 2 {
		t.Fatalf("grouped tags = %v; want tags from both source records", grouped.Tags)
	}

	filtered := request("/api/bookmarks?connector=older")
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Connector != "newer" || len(filtered.Items[0].Sources) != 2 {
		t.Fatalf("source-filtered group = %+v; want canonical title retained with its primary and alternate", filtered)
	}
	searched := request("/api/bookmarks?q=Fantasy")
	if searched.Total != 1 || len(searched.Items) != 1 || len(searched.Items[0].Sources) != 2 {
		t.Fatalf("alternate-source tag search = %+v; want one canonical title", searched)
	}
}

func TestCanonicalBookmarkSourcesExposePerSourceDownloadUsage(t *testing.T) {
	const titleID = "shared-title"
	sources := []model.CanonicalTitleSource{
		{TitleID: titleID, Title: "Shared Story", Connector: "working", MangaID: "working-id", SourceTitle: "Shared Story", IsPrimary: true},
		{TitleID: titleID, Title: "Shared Story", Connector: "dead", MangaID: "dead-id", SourceTitle: "Shared Story"},
	}
	items := []model.Bookmark{
		{Connector: "working", MangaID: "working-id", Title: "Shared Story", DownloadedBytes: 4096, DownloadedChapters: 3, DownloadedPages: 72},
		{Connector: "dead", MangaID: "dead-id", Title: "Shared Story"},
	}
	grouped := groupCanonicalBookmarks(items, sources, map[string][]model.CachedChapter{}, map[string]map[string]struct{}{}, true)
	if len(grouped) != 1 || len(grouped[0].Sources) != 2 {
		t.Fatalf("canonical groups = %+v; want one title with both source records", grouped)
	}
	byConnector := make(map[string]model.CanonicalTitleSource, len(grouped[0].Sources))
	for _, source := range grouped[0].Sources {
		byConnector[source.Connector] = source
	}
	if got := byConnector["working"]; got.DownloadedBytes != 4096 || got.DownloadedChapters != 3 || got.DownloadedPages != 72 {
		t.Fatalf("working source usage = %+v; want 4096 bytes, 3 chapters, 72 pages", got)
	}
	if got := byConnector["dead"]; got.DownloadedBytes != 0 || got.DownloadedChapters != 0 || got.DownloadedPages != 0 {
		t.Fatalf("dead source usage = %+v; want zero source-level downloads", got)
	}
}

func TestCanonicalBookmarkRollupDeduplicatesIdenticalMangaDexUUIDAliases(t *testing.T) {
	const titleID = "gachiakuta"
	const mangadexUUID = "192aa767-2479-42c1-9780-8d65a2efd36a"
	const mangadexURL = "https://mangadex.org/title/192aa767-2479-42c1-9780-8d65a2efd36a/gachiakuta"
	fullKey := downloadUsageKey("mangadex", mangadexURL)
	rawKey := downloadUsageKey("mangadex", mangadexUUID)
	komikKey := downloadUsageKey("komikindo", "/manga/gachiakuta/")
	pillKey := downloadUsageKey("mangapill", "https://mangapill.com/manga/6037/gachiakuta")

	sources := []model.CanonicalTitleSource{
		{TitleID: titleID, Title: "Gachiakuta", Connector: "mangadex", MangaID: mangadexURL, SourceTitle: "Gachiakuta", IsPrimary: true},
		{TitleID: titleID, Title: "Gachiakuta", Connector: "komikindo", MangaID: "/manga/gachiakuta/", SourceTitle: "Gachiakuta"},
		{TitleID: titleID, Title: "Gachiakuta", Connector: "mangadex", MangaID: mangadexUUID, SourceTitle: "Gachiakuta"},
		{TitleID: titleID, Title: "Gachiakuta", Connector: "mangapill", MangaID: "https://mangapill.com/manga/6037/gachiakuta", SourceTitle: "Gachiakuta"},
	}
	items := []model.Bookmark{
		{Connector: "mangadex", MangaID: mangadexURL, Title: "Gachiakuta", DownloadedBytes: 129488598, DownloadedChapters: 6, DownloadedPages: 102},
		{Connector: "komikindo", MangaID: "/manga/gachiakuta/", Title: "Gachiakuta", DownloadedBytes: 22846278, DownloadedChapters: 5, DownloadedPages: 86},
		{Connector: "mangadex", MangaID: mangadexUUID, Title: "Gachiakuta", DownloadedBytes: 129488598, DownloadedChapters: 6, DownloadedPages: 102},
		{Connector: "mangapill", MangaID: "https://mangapill.com/manga/6037/gachiakuta", Title: "Gachiakuta", DownloadedBytes: 112915445, DownloadedChapters: 4, DownloadedPages: 184},
	}
	chapterCache := []model.CachedChapter{
		{ID: "chapter-1", Title: "Chapter 1", Language: "en"},
		{ID: "chapter-2", Title: "Chapter 2", Language: "en"},
	}
	cachedByTitle := map[string][]model.CachedChapter{
		fullKey:  append([]model.CachedChapter(nil), chapterCache...),
		rawKey:   append([]model.CachedChapter(nil), chapterCache...),
		komikKey: {{ID: "komik-3", Title: "Chapter 3", Language: "id"}},
		pillKey:  {{ID: "pill-4", Title: "Chapter 4", Language: "en"}},
	}
	chapterOneKey := domain.ChapterTitleKey("Chapter 1", "en")
	chapterTwoKey := domain.ChapterTitleKey("Chapter 2", "en")
	downloadedByTitle := map[string]map[string]struct{}{
		fullKey:  {chapterOneKey: {}, chapterTwoKey: {}},
		rawKey:   {chapterOneKey: {}, chapterTwoKey: {}},
		komikKey: {domain.ChapterTitleKey("Chapter 3", "id"): {}},
		pillKey:  {domain.ChapterTitleKey("Chapter 4", "en"): {}},
	}

	grouped := groupCanonicalBookmarks(items, sources, cachedByTitle, downloadedByTitle, true)
	if len(grouped) != 1 {
		t.Fatalf("canonical titles = %d; want one", len(grouped))
	}
	got := grouped[0]
	if got.SourceCount != 3 || len(got.Sources) != 3 {
		t.Fatalf("source count = %d, sources=%+v; want one MangaDex source plus KomikIndo and MangaPill", got.SourceCount, got.Sources)
	}
	if got.DownloadedBytes != 265250321 || got.DownloadedPages != 372 {
		t.Fatalf("download usage = %d bytes/%d pages; want duplicate MangaDex alias counted once (265250321 bytes/372 pages)", got.DownloadedBytes, got.DownloadedPages)
	}
	if got.KnownChapters != 4 || got.DownloadedChapters != 4 || !got.FullyDownloaded {
		t.Fatalf("chapter rollup = %d/%d fully=%v; want four unique downloaded chapters", got.DownloadedChapters, got.KnownChapters, got.FullyDownloaded)
	}

	changedCache := append([]model.CachedChapter(nil), cachedByTitle[rawKey]...)
	changedCache = append(changedCache, model.CachedChapter{ID: "chapter-3", Title: "Chapter 3", Language: "en"})
	cachedByTitle[rawKey] = changedCache
	grouped = groupCanonicalBookmarks(items, sources, cachedByTitle, downloadedByTitle, true)
	if len(grouped) != 1 || grouped[0].SourceCount != 4 {
		t.Fatalf("different MangaDex alias snapshots were collapsed: %+v; want both source rows preserved", grouped)
	}
}

func TestBookmarkSearchMatchesDeduplicatedMangaDexUUIDAlias(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const mangaUUID = "192aa767-2479-42c1-9780-8d65a2efd36a"
	_, err = store.AddBookmarks(ctx, []model.Bookmark{
		{Connector: "mangadex", ConnectorName: "MangaDex", MangaID: "https://mangadex.org/title/" + mangaUUID + "/gachiakuta", Title: "Gachiakuta"},
		{Connector: "mangadex", ConnectorName: "MangaDex", MangaID: mangaUUID, Title: "Gachiakuta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	chapter := model.CachedChapter{ID: "chapter-1", Title: "Chapter 1", Language: "en"}
	if err := store.ReplaceChapterCache(ctx, "mangadex", "https://mangadex.org/title/"+mangaUUID+"/gachiakuta", []model.CachedChapter{chapter}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "mangadex", mangaUUID, []model.CachedChapter{chapter}); err != nil {
		t.Fatal(err)
	}
	scanner := domain.NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	app := New(store, domain.NewLibrary(store, filepath.Join(root, "legacy.json")), scanner, root, filepath.Join(root, "library.sqlite"), filepath.Join(root, "downloads")).App()
	response, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/bookmarks?q="+mangaUUID+"&limit=10&page=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET bookmark search status = %d", response.StatusCode)
	}
	var result struct {
		Total int              `json:"total"`
		Items []model.Bookmark `json:"items"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 || len(result.Items) != 1 || result.Items[0].SourceCount != 1 || len(result.Items[0].Sources) != 1 {
		t.Fatalf("raw UUID search result = %+v; want one canonical title with one visible MangaDex identity", result)
	}
}

func TestBookmarkRollupMergesCrossConnectorChapterVariants(t *testing.T) {
	const titleID = "noisering"
	const primaryID = "mangapill-noisering"
	const alternateID = "comick-noisering"
	sources := []model.CanonicalTitleSource{
		{TitleID: titleID, Title: "Noisering", Connector: "mangapill", MangaID: primaryID, IsPrimary: true},
		{TitleID: titleID, Title: "Noisering", Connector: "comick", MangaID: alternateID},
	}
	items := []model.Bookmark{
		{Connector: "mangapill", MangaID: primaryID, Title: "Noisering"},
		{Connector: "comick", MangaID: alternateID, Title: "Noisering"},
	}
	cachedByTitle := map[string][]model.CachedChapter{}
	primaryKey := downloadUsageKey("mangapill", primaryID)
	for chapter := 1; chapter <= 14; chapter++ {
		cachedByTitle[primaryKey] = append(cachedByTitle[primaryKey], model.CachedChapter{
			ID:       fmt.Sprintf("mangapill-%d", chapter),
			Title:    fmt.Sprintf("Chapter %d", chapter),
			Language: "en",
		})
	}
	alternateTitles := []string{
		"Ch.14 - Decision [MangaPlus]", "Ch.13 - Teeter [MangaPlus]", "Ch.12 - Tentacles [MangaPlus]",
		"Ch.11 - Back Room [MangaPlus]", "Ch.10 - Suspicion [MangaPlus]", "Ch.9 - Unacquainted [MangaPlus]",
		"Ch.8 - Darken [MangaPlus]", "Ch.8 - Darken [Official]", "Ch.7 - Starfish [MangaPlus]",
		"Ch.6 - Negotiation [MangaPlus]", "Ch.6 - Negotiation [Official]", "Ch.5 - Gunfire [MangaPlus]",
		"Ch.5 - Gunfire [Official]", "Ch.4 - Revelation [MangaPlus]", "Ch.3 - Grope [MangaPlus]",
		"Ch.2 - Dive [MangaPlus]", "Ch.2 - Dive [Official]", "Vol.1 Ch.1 - Hell Sea [MangaPlus]",
		"Ch.1 - Hell Sea [Official]",
	}
	alternateKey := downloadUsageKey("comick", alternateID)
	for index, title := range alternateTitles {
		cachedByTitle[alternateKey] = append(cachedByTitle[alternateKey], model.CachedChapter{
			ID:       fmt.Sprintf("comick-%d", index+1),
			Title:    title,
			Language: "en",
		})
	}
	downloadedByTitle := map[string]map[string]struct{}{primaryKey: {}}
	for chapter := 1; chapter <= 14; chapter++ {
		downloadedByTitle[primaryKey][domain.ChapterTitleKey(fmt.Sprintf("Chapter %d", chapter), "en")] = struct{}{}
	}

	got := groupCanonicalBookmarks(items, sources, cachedByTitle, downloadedByTitle, true)
	if len(got) != 1 {
		t.Fatalf("canonical titles = %d; want one", len(got))
	}
	if got[0].KnownChapters != 14 || got[0].DownloadedChapters != 14 || !got[0].FullyDownloaded {
		t.Fatalf("Noisering download rollup = known %d, downloaded %d, fullyDownloaded %v; want 14/14 and finished", got[0].KnownChapters, got[0].DownloadedChapters, got[0].FullyDownloaded)
	}
}

func TestBookmarkRollupKeepsDecimalChaptersDistinct(t *testing.T) {
	const connector = "mangak"
	const mangaID = "https://mangak.io/titles/decimal-chapters"
	key := downloadUsageKey(connector, mangaID)
	items := []model.Bookmark{{Connector: connector, MangaID: mangaID, Title: "Decimal Chapters"}}
	cachedByTitle := map[string][]model.CachedChapter{
		key: {
			{ID: "chapter-7", Title: "Chapter 7", Language: "en"},
			{ID: "chapter-7.1", Title: "Chapter 7.1", Language: "en"},
		},
	}
	decimalChapterOnly := map[string]map[string]struct{}{
		key: {domain.ChapterTitleKey("Chapter 7.1", "en"): {}},
	}

	got := groupCanonicalBookmarks(items, nil, cachedByTitle, decimalChapterOnly, true)
	if len(got) != 1 || got[0].KnownChapters != 2 || got[0].DownloadedChapters != 1 || got[0].FullyDownloaded {
		t.Fatalf("decimal-only rollup = %+v; want 1/2 downloaded and unfinished", got)
	}

	allDownloaded := map[string]map[string]struct{}{
		key: {
			domain.ChapterTitleKey("Chapter 7", "en"):   {},
			domain.ChapterTitleKey("Chapter 7.1", "en"): {},
		},
	}
	got = groupCanonicalBookmarks(items, nil, cachedByTitle, allDownloaded, true)
	if len(got) != 1 || got[0].KnownChapters != 2 || got[0].DownloadedChapters != 2 || !got[0].FullyDownloaded {
		t.Fatalf("complete decimal rollup = %+v; want 2/2 downloaded and finished", got)
	}
}

func TestBookmarkChapterSetKeepsLanguagesAndAmbiguousVolumesSeparate(t *testing.T) {
	chapters := newBookmarkChapterSet()
	chapters.add("Vol.1 Ch.1 - First", "en")
	chapters.add("Vol.2 Ch.1 - First", "en")
	chapters.add("Chapter 1 - First", "id")
	if got := chapters.count(); got != 3 {
		t.Fatalf("distinct chapter count = %d; want two volumes and one Indonesian chapter", got)
	}
	if chapters.contains("Chapter 1 - First", "en") {
		t.Fatal("volume-less English chapter matched two different volumes; want ambiguous match rejected")
	}
	if !chapters.contains("Chapter 1 - First", "id") {
		t.Fatal("same Indonesian chapter should still be found")
	}
}

func TestLinkCanonicalTitleSourceRoute(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{
		{Connector: "primary", MangaID: "series-1", Title: "Time Before Time"},
		{Connector: "alternate", MangaID: "series-2021", Title: "Time Before Time (2021-)"},
	}); err != nil {
		t.Fatal(err)
	}
	app := New(store, domain.NewLibrary(store, filepath.Join(root, "legacy.json")), domain.NewScanner(store, root, false, ".cbz"), root, databasePath, root).App()
	request := httptest.NewRequest(http.MethodPost, "/api/bookmarks/link-source", strings.NewReader(`{"sourceConnector":"alternate","sourceMangaId":"series-2021","targetConnector":"primary","targetMangaId":"series-1"}`))
	request.Header.Set("Content-Type", "application/json")
	response, err := app.Test(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/bookmarks/link-source status = %d", response.StatusCode)
	}
	var result struct {
		Linked         bool                 `json:"linked"`
		CanonicalTitle model.CanonicalTitle `json:"canonicalTitle"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if !result.Linked || result.CanonicalTitle.ID == "" {
		t.Fatalf("link result = %+v; want linked canonical title", result)
	}
	bookmarkResponse, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/bookmarks?limit=50", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer bookmarkResponse.Body.Close()
	var bookmarks struct {
		Items []model.Bookmark `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.NewDecoder(bookmarkResponse.Body).Decode(&bookmarks); err != nil {
		t.Fatal(err)
	}
	if bookmarks.Total != 1 || len(bookmarks.Items) != 1 || bookmarks.Items[0].SourceCount != 2 {
		t.Fatalf("bookmarks after source link = %+v; want one canonical title with two sources", bookmarks)
	}
	for _, source := range bookmarks.Items[0].Sources {
		if source.Connector == "alternate" && source.SourceTitle != "Time Before Time (2021-)" {
			t.Fatalf("alternate source metadata changed: %+v", source)
		}
	}
}
