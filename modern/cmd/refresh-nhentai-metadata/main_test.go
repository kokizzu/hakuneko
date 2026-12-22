package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestBookmarkNeedsRefresh(t *testing.T) {
	current := model.Bookmark{Connector: "nhentai", MangaID: "123", Title: "Proper title"}
	tests := []struct {
		name     string
		bookmark model.Bookmark
		chapters []model.CachedChapter
		want     bool
	}{
		{name: "placeholder title", bookmark: model.Bookmark{Connector: "nhentai", MangaID: "123", Title: "nHentai gallery 123"}, chapters: []model.CachedChapter{{Title: "Oneshot"}}, want: true},
		{name: "missing cache", bookmark: current, want: true},
		{name: "old chapter label", bookmark: current, chapters: []model.CachedChapter{{Title: "Chapter 1"}}, want: true},
		{name: "multiple cached chapters", bookmark: current, chapters: []model.CachedChapter{{Title: "Oneshot"}, {Title: "Chapter 2"}}, want: true},
		{name: "current metadata", bookmark: current, chapters: []model.CachedChapter{{Title: "Oneshot"}}, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bookmarkNeedsRefresh(test.bookmark, test.chapters); got != test.want {
				t.Fatalf("bookmarkNeedsRefresh() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestAlreadyCurrentCount(t *testing.T) {
	for _, test := range []struct {
		name      string
		bookmarks int
		stale     int
		want      int
	}{
		{name: "all current", bookmarks: 259, stale: 0, want: 259},
		{name: "mixed", bookmarks: 12, stale: 5, want: 7},
		{name: "all stale", bookmarks: 8, stale: 8, want: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := countAlreadyCurrent(test.bookmarks, test.stale); got != test.want {
				t.Fatalf("countAlreadyCurrent(%d, %d) = %d, want %d", test.bookmarks, test.stale, got, test.want)
			}
		})
	}
}

func TestValidateRefreshResult(t *testing.T) {
	if err := validateRefreshResult([]domain.Chapter{{Title: "Oneshot", MangaTitle: "Proper title"}}); err != nil {
		t.Fatalf("validateRefreshResult() = %v, want success", err)
	}
	for _, chapters := range [][]domain.Chapter{
		{{Title: "Chapter 1", MangaTitle: "Proper title"}},
		{{Title: "Oneshot", MangaTitle: "nHentai gallery 123"}},
		{{Title: "Oneshot", MangaTitle: "Proper title"}, {Title: "Chapter 2", MangaTitle: "Proper title"}},
	} {
		if err := validateRefreshResult(chapters); err == nil {
			t.Fatalf("validateRefreshResult(%#v) succeeded, want error", chapters)
		}
	}
}

func TestBackupDatabaseIncludesCurrentBookmarkData(t *testing.T) {
	ctx := context.Background()
	source := filepath.Join(t.TempDir(), "source.sqlite")
	store, err := model.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{{Connector: "nhentai", MangaID: "123", Title: "Proper title"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	backup, err := backupDatabase(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(backup)) })
	backupStore, err := model.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer backupStore.Close()
	bookmark, err := backupStore.GetBookmark(ctx, "nhentai", "123")
	if err != nil {
		t.Fatal(err)
	}
	if bookmark.Title != "Proper title" {
		t.Fatalf("backup title = %q, want %q", bookmark.Title, "Proper title")
	}
}

func TestBackupDatabaseRefusesHomeTMPDIR(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source.sqlite")
	store, err := model.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", home)
	if _, err := backupDatabase(context.Background(), source); err == nil || !strings.Contains(err.Error(), "outside the home directory") {
		t.Fatalf("backupDatabase() error = %v; want home-directory TMPDIR refusal", err)
	}
}
