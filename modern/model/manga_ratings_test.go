package model

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeRatingTitleUsesUnicodeFoldAndAlphanumericCharacters(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"Café—東京!", "cafe東京"},
		{"Straße & 42", "strasse42"},
		{"ガンダム・A", "カンタムa"},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			if got := NormalizeRatingTitle(test.input); got != test.want {
				t.Fatalf("NormalizeRatingTitle(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestMALRatingResolverMatchesExactAliasesAndRejectsAmbiguousOrIneligible(t *testing.T) {
	catalog := csvFixture(t,
		[]string{"id", "title", "alternative_titles", "nsfw", "genres", "media_type"},
		[]string{"1", "Café's Story ふりがな", `{"en":"English Name","ja":"日本語題名","synonyms":["Romaji Title","Alt Alias"]}`, "white", `[{"id":1,"name":"Action"}]`, "manga"},
		[]string{"2", "Another Work", `{"synonyms":["English Name"]}`, "white", `[]`, "manga"},
		[]string{"3", "Adult Catalog Title", `{"en":"Adult Alias"}`, "black", `[]`, "manga"},
		[]string{"4", "Novel Work", `{}`, "white", `[]`, "light_novel"},
		[]string{"5", "Invalid Score Work", `{}`, "grey", `[]`, "manga"},
		[]string{"6", "No Ranking Work", `{}`, "gray", `[]`, "manga"},
		[]string{"7", "Conflicting Ranking Work", `{}`, "gray", `[]`, "manga"},
	)
	rankings := csvFixture(t,
		[]string{"id", "title", "mean", "rank", "popularity", "num_list_users", "num_scoring_users"},
		[]string{"1", "Café's Story", "8.75", "10", "20", "300", "250"},
		[]string{"2", "Another Work", "7.5", "20", "30", "100", "80"},
		[]string{"3", "Adult Catalog Title", "9.1", "30", "40", "90", "70"},
		[]string{"4", "Novel Work", "8.2", "40", "50", "80", "60"},
		[]string{"5", "Invalid Score Work", "10.1", "50", "60", "70", "50"},
		[]string{"7", "Conflicting Ranking Work", "8.1", "60", "70", "60", "40"},
		[]string{"7", "Conflicting Ranking Work", "8.2", "60", "70", "60", "40"},
	)
	resolver, err := ParseMALRatingDatasets(strings.NewReader(catalog), strings.NewReader(rankings))
	if err != nil {
		t.Fatal(err)
	}

	for _, title := range []string{"Café's Story ふりがな", "Romaji Title", "日本語題名", "Alt Alias"} {
		got := resolver.Resolve(title)
		if got.MALID != "1" || got.Rating == nil || *got.Rating != 8.75 || got.RatingCount == nil || *got.RatingCount != 250 {
			t.Errorf("Resolve(%q) = %+v; want MAL 1 rated 8.75 / 250", title, got)
		}
	}
	if got := resolver.Resolve("English Name"); !strings.HasPrefix(got.MatchStatus, "Ambiguous:") || got.Rating != nil {
		t.Errorf("ambiguous alias = %+v; want no assigned rating", got)
	}
	if got := resolver.Resolve("Adult Alias"); got.MatchStatus != "Outside general manga catalog scope" || got.Rating != nil {
		t.Errorf("ineligible item = %+v; want excluded", got)
	}
	if got := resolver.Resolve("Novel Work"); got.MatchStatus != "Outside general manga catalog scope" || got.Rating != nil {
		t.Errorf("light novel = %+v; want excluded", got)
	}
	if got := resolver.Resolve("Invalid Score Work"); got.MALID != "5" || got.Rating != nil || got.MatchStatus != "Matched, score unavailable or conflicting" {
		t.Errorf("invalid score = %+v; want matched title without score", got)
	}
	if got := resolver.Resolve("No Ranking Work"); got.MALID != "6" || got.Rating != nil {
		t.Errorf("missing ranking = %+v; want matched title without score", got)
	}
	if got := resolver.Resolve("Conflicting Ranking Work"); got.MALID != "7" || got.Rating != nil {
		t.Errorf("conflicting ranking = %+v; want no guessed score", got)
	}
	if got := resolver.Resolve("[circle] uncertain archive title"); got.MatchStatus != "Archive edition; not assessed" || got.MALID != "" {
		t.Errorf("archive title = %+v; want not assessed", got)
	}
	if got := resolver.Resolve("unknown work"); got.MatchStatus != "No exact title/alias match" || got.Rating != nil {
		t.Errorf("unknown title = %+v; want unrated", got)
	}
}

func TestMALRatingDatasetsRejectMissingSchema(t *testing.T) {
	_, err := ParseMALRatingDatasets(
		strings.NewReader("id,title\n1,Only a partial catalog\n"),
		strings.NewReader("id,mean\n1,8.0\n"),
	)
	if err == nil || !strings.Contains(err.Error(), "missing required column") {
		t.Fatalf("ParseMALRatingDatasets() error = %v; want missing required catalog column", err)
	}
}

func TestMangaRatingDatasetCachePersistsCompressedDataAndChecksHash(t *testing.T) {
	store := newMangaRatingTestStore(t)
	ctx := context.Background()
	content := []byte("id,title\n1,Repeated data repeated data repeated data\n")
	if err := store.SaveMangaRatingDataset(ctx, MALCatalogDataset, `"etag-1"`, "yesterday", content, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.MangaRatingDataset(ctx, MALCatalogDataset)
	if err != nil || !found {
		t.Fatalf("MangaRatingDataset() found=%v err=%v", found, err)
	}
	if !bytes.Equal(got.CSV, content) || got.ETag != `"etag-1"` || got.FetchedAt.Unix() != 100 {
		t.Fatalf("cached dataset = %+v; want content and validators preserved", got)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE manga_rating_dataset_cache SET compressed_csv=? WHERE dataset=?`, []byte("invalid gzip"), MALCatalogDataset); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.MangaRatingDataset(ctx, MALCatalogDataset); err == nil || found {
		t.Fatalf("corrupt cache found=%v err=%v; want hash/decompression error", found, err)
	}
}

func TestOpenAddsRatingSchemaWithoutChangingBookmarksOrReadProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE bookmarks (connector TEXT NOT NULL, manga_id TEXT NOT NULL, connector_name TEXT NOT NULL DEFAULT '', title TEXT NOT NULL, tags_json TEXT NOT NULL DEFAULT '[]', imported_at INTEGER NOT NULL, PRIMARY KEY(connector,manga_id));
CREATE TABLE reading_progress (connector TEXT NOT NULL, manga_id TEXT NOT NULL, chapter_id TEXT NOT NULL DEFAULT '', title_key TEXT NOT NULL DEFAULT '', chapter_title TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'started', page_number INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL, PRIMARY KEY(connector,manga_id));
INSERT INTO bookmarks(connector,manga_id,title,imported_at) VALUES('fixture','existing','Existing Manga',100);
INSERT INTO reading_progress(connector,manga_id,chapter_title,status,page_number,updated_at) VALUES('fixture','existing','Chapter 7','started',18,200);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmarks, total, err := store.ListBookmarks(context.Background(), "", "", 10, 0)
	if err != nil || total != 1 || len(bookmarks) != 1 {
		t.Fatalf("migrated bookmarks total=%d rows=%d err=%v", total, len(bookmarks), err)
	}
	if bookmarks[0].Title != "Existing Manga" || bookmarks[0].LastReadChapter != "Chapter 7" || bookmarks[0].LastReadPage != 18 {
		t.Fatalf("bookmark or read progress changed during schema migration: %+v", bookmarks[0])
	}
	if _, err := store.MangaRatingDatasetHashes(context.Background()); err != nil {
		t.Fatalf("rating dataset schema missing after migration: %v", err)
	}
	if _, err := store.ListAdImageSignatures(context.Background(), ""); err != nil {
		t.Fatalf("ad image signature schema missing after migration: %v", err)
	}
}

func TestImportPartialRatingsIsSafeAndPreservesBookmarkAndReadingState(t *testing.T) {
	ctx := context.Background()
	store := newMangaRatingTestStore(t)
	bookmarks := []Bookmark{
		{Connector: "fixture-a", MangaID: "one", Title: "The Greatest Estate Designer"},
		{Connector: "fixture-b", MangaID: "two", Title: "The Greatest Estate Designer"},
		{Connector: "fixture", MangaID: "candidate", Title: "Candidate Title"},
	}
	if count, err := store.AddBookmarks(ctx, bookmarks); err != nil || count != len(bookmarks) {
		t.Fatalf("AddBookmarks() = %d, %v; want %d", count, err, len(bookmarks))
	}
	if err := store.RecordReadingProgressAtPage(ctx, "fixture-a", "one", "chapter-3", "title-key", "Chapter 3", 7); err != nil {
		t.Fatal(err)
	}
	importedAt := time.Unix(1_800_000_000, 0).UTC()
	if err := store.SaveMangaRatingDataset(ctx, MALCatalogDataset, "", "", []byte(csvFixture(t,
		[]string{"id", "title", "alternative_titles", "nsfw", "genres", "media_type"},
		[]string{"1", "The Greatest Estate Developer", `{}`, "white", `[]`, "manga"},
	)), importedAt); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMangaRatingDataset(ctx, MALRankingDataset, "", "", []byte(csvFixture(t,
		[]string{"id", "title", "mean", "rank", "popularity", "num_list_users", "num_scoring_users"},
		[]string{"1", "The Greatest Estate Developer", "9.11", "1", "1", "1000", "800"},
	)), importedAt); err != nil {
		t.Fatal(err)
	}
	csvData := csvFixture(t,
		[]string{"Original line", "Original title", "MAL score / 10", "AniList score / 10", "Matched catalog title", "MAL rating count (if reported)", "Match status", "Source URL"},
		[]string{"1", "The Greatest Estate Designer", "9.11", "", "The Greatest Estate Developer", "50426", "Verified alias", "https://topanimanga.com/manga/archive/2026-12-10/list"},
		[]string{"2", "The Greatest Estate Designer", "9.11", "", "The Greatest Estate Developer", "50426", "Verified alias", "https://topanimanga.com/manga/archive/2026-12-10/list"},
		[]string{"3", "Candidate Title", "9.90", "", "Candidate Title", "10", "Candidate: uncertain title", "https://example.com/candidate"},
		[]string{"4", "Bad Score", "10.01", "", "Bad Score", "10", "Verified", "https://example.com/invalid"},
		[]string{"5", "No Bookmark", "8.00", "", "No Bookmark", "1", "Verified", "https://example.com/missing"},
		[]string{"6", "Conflict", "7.50", "", "Conflict A", "20", "Verified", "https://example.com/conflict-a"},
		[]string{"7", "Conflict", "7.75", "", "Conflict B", "20", "Verified", "https://example.com/conflict-b"},
	)
	summary, err := store.ImportMangaRatingsPartialCSV(ctx, strings.NewReader(csvData), importedAt)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Rows != 7 || summary.VerifiedRows != 6 || summary.Imported != 2 || summary.Unmatched != 1 || summary.Skipped != 1 || summary.Invalid != 1 || summary.Conflicts != 1 {
		t.Fatalf("partial rating import summary = %+v", summary)
	}
	rows, total, err := store.ListBookmarks(ctx, "", "", 10, 0)
	if err != nil || total != 3 || len(rows) != 3 {
		t.Fatalf("bookmarks after rating import total=%d rows=%d err=%v", total, len(rows), err)
	}
	for _, row := range rows {
		if row.Title == "The Greatest Estate Designer" {
			if row.Rating == nil || *row.Rating != 9.11 || row.RatingCount == nil || *row.RatingCount != 50426 || row.RatingMALID != "1" || row.RatingMatchedTitle != "The Greatest Estate Developer" || row.RatingSourceURL != "https://topanimanga.com/manga/archive/2026-12-10/list" || row.RatingMatchStatus != "Verified alias" || row.RatingUpdatedAt == nil || !row.RatingUpdatedAt.Equal(importedAt) {
				t.Errorf("imported row = %+v; want only provided verified metadata", row)
			}
			if row.Connector == "fixture-a" && (row.LastReadChapter != "Chapter 3" || row.LastReadPage != 7) {
				t.Errorf("reading state changed during rating import: %+v", row)
			}
		} else if row.Rating != nil {
			t.Errorf("uncertain/unmatched row received rating: %+v", row)
		}
	}
}

func TestMangaRatingRefreshStatePersists(t *testing.T) {
	store := newMangaRatingTestStore(t)
	ctx := context.Background()
	want := MangaRatingRefreshState{State: "complete", StartedAt: time.Unix(10, 0).UTC(), UpdatedAt: time.Unix(20, 0).UTC(), Total: 10, Matched: 4, Unmatched: 6}
	if err := store.SetMangaRatingRefreshState(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := store.MangaRatingRefreshStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != want.State || got.Total != want.Total || got.Matched != want.Matched || got.Unmatched != want.Unmatched || !got.StartedAt.Equal(want.StartedAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("MangaRatingRefreshStatus() = %+v, want %+v", got, want)
	}
}

func newMangaRatingTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func csvFixture(t *testing.T, rows ...[]string) string {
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
	return output.String()
}

func ExampleNormalizeRatingTitle() {
	fmt.Println(NormalizeRatingTitle("Boku no Café!"))
	// Output: bokunocafe
}
