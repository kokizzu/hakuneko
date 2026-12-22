package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestBuildPlanBackfillsOnlyLaterMappedMarkers(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []model.Bookmark{
		{Connector: "fixture", ConnectorName: "Fixture", MangaID: "behind", Title: "Behind"},
		{Connector: "fixture", ConnectorName: "Fixture", MangaID: "ahead", Title: "Ahead"},
		{Connector: "fixture", ConnectorName: "Fixture", MangaID: "new", Title: "New"},
	}
	if _, err := store.AddBookmarks(ctx, bookmarks); err != nil {
		t.Fatal(err)
	}
	chapters := []model.CachedChapter{
		{ID: "ch1", Title: "Chapter 1", Language: "en"},
		{ID: "ch2", Title: "Chapter 2", Language: "en"},
		{ID: "ch3", Title: "Chapter 3", Language: "en"},
		{ID: "ch4", Title: "Chapter 4", Language: "en"},
	}
	for _, mangaID := range []string{"behind", "ahead", "new"} {
		if err := store.ReplaceChapterCache(ctx, "fixture", mangaID, chapters); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "behind", "ch2", domain.ChapterTitleKey("Chapter 2", "en"), "Chapter 2"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChapterReadState(ctx, "fixture", "behind", "ch3", domain.ChapterTitleKey("Chapter 3", "en"), "Chapter 3", true); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgress(ctx, "fixture", "ahead", "ch4", domain.ChapterTitleKey("Chapter 4", "en"), "Chapter 4"); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "chaptermarks.json")
	data := []byte(`[
 {"connectorID":"fixture","mangaID":"behind","chapterID":"ch3","chapterTitle":"Chapter 3"},
 {"connectorID":"fixture","mangaID":"ahead","chapterID":"ch2","chapterTitle":"Chapter 2"},
 {"connectorID":"fixture","mangaID":"new","chapterID":3,"chapterTitle":"Chapter 3"},
 {"connectorID":"fixture","mangaID":"deleted","chapterID":"ch3","chapterTitle":"Chapter 3"}
]`)
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := buildPlan(ctx, store, databasePath, source)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.LegacyMarkers != 4 || plan.Summary.MatchedBookmarks != 3 || plan.Summary.Unbookmarked != 1 || plan.Summary.AlreadyAtOrPastMarker != 1 || plan.Summary.Proposed != 2 {
		t.Fatalf("plan summary = %+v", plan.Summary)
	}
	if plan.Items[0].MangaID != "behind" || plan.Items[0].Status != model.ReadingStatusRead {
		t.Fatalf("existing explicit completion was not preserved in plan: %+v", plan.Items[0])
	}
	if plan.Items[1].MangaID != "new" || plan.Items[1].ChapterID != "ch3" || plan.Items[1].TitleKey != domain.ChapterTitleKey("Chapter 3", "en") || plan.Items[1].Status != model.ReadingStatusStarted {
		t.Fatalf("numeric legacy ID was not resolved conservatively: %+v", plan.Items[1])
	}
}

func TestBuildPlanSkipsAmbiguousLegacyChapterTitles(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "fixture", MangaID: "ambiguous", Title: "Ambiguous"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceChapterCache(ctx, "fixture", "ambiguous", []model.CachedChapter{
		{ID: "chapter-en", Title: "Chapter 1", Language: "en"},
		{ID: "chapter-id", Title: "Chapter 1", Language: "id"},
	}); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "chaptermarks.json")
	if err := os.WriteFile(source, []byte(`[{"connectorID":"fixture","mangaID":"ambiguous","chapterID":"old-id","chapterTitle":"Chapter 1"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := buildPlan(ctx, store, databasePath, source)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.AmbiguousChapterMatch != 1 || plan.Summary.Proposed != 0 {
		t.Fatalf("ambiguous marker plan = %+v", plan.Summary)
	}
}

func TestResolveLegacyChapterPrefersExactIDAndExactTitle(t *testing.T) {
	chapters := []model.CachedChapter{
		{ID: "ch1-en", Title: "Chapter 1 [Group A]", Language: "en"},
		{ID: "ch1-id", Title: "Chapter 1 [Group B]", Language: "id"},
		{ID: "ch2-id", Title: "Chapter 2 [Group C]", Language: "id"},
	}
	resolved, state := resolveLegacyChapter("ch1-id", "Chapter 1", chapters)
	if state != "matched" || resolved.ID != "ch1-id" {
		t.Fatalf("exact ID match = %+v, %q", resolved, state)
	}
	resolved, state = resolveLegacyChapter("missing", "Chapter 2 [Group C]", chapters)
	if state != "matched" || resolved.ID != "ch2-id" {
		t.Fatalf("unique normalized title match = %+v, %q", resolved, state)
	}
	if _, state := resolveLegacyChapter("missing", "Chapter 1", chapters); state != "ambiguous" {
		t.Fatalf("ambiguous normalized title match = %q", state)
	}
}

func TestScalarStringAcceptsJSONStringAndNumber(t *testing.T) {
	for _, test := range []struct{ raw, want string }{{`"  abc "`, "abc"}, {`12345`, "12345"}} {
		got, err := scalarString([]byte(test.raw))
		if err != nil || got != test.want {
			t.Fatalf("scalarString(%s) = %q, %v; want %q", test.raw, got, err, test.want)
		}
	}
	if _, err := scalarString([]byte(`{"id":1}`)); err == nil {
		t.Fatal("scalarString accepted an object")
	}
}

func TestVerifyBackupRejectsHomePathBeforeReadingBackup(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(home, ".local", "state", "codex", "hakuneko-reading-backup-regression.sqlite")
	if err := verifyBackup(backup, filepath.Join(t.TempDir(), "library.sqlite"), time.Time{}); err == nil || !strings.Contains(err.Error(), "outside the home directory") {
		t.Fatalf("verifyBackup() error = %v; want home-directory refusal", err)
	}
}
