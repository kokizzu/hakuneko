package model

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBookmarkTagsPersistAndCanBeSearched(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/123/", Title: "nHentai gallery 123"}
	if added, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one insert", added, err)
	}
	wantTags := []string{"Action", "Fantasy"}
	if err := store.UpdateBookmarkMetadata(ctx, bookmark.Connector, bookmark.MangaID, "Proper Gallery Title", []string{"Fantasy", "Action", " fantasy "}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Proper Gallery Title" || !reflect.DeepEqual(got.Tags, wantTags) {
		t.Fatalf("bookmark metadata = title %q tags %v; want title %q tags %v", got.Title, got.Tags, "Proper Gallery Title", wantTags)
	}
	results, total, err := store.ListBookmarks(ctx, "fantasy", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(results) != 1 || results[0].MangaID != bookmark.MangaID {
		t.Fatalf("tag search = total %d, rows %+v; want the bookmark", total, results)
	}
}

func TestUpdateBookmarkTitleIfExpectedPreservesDownloadAndReadState(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	bookmark := Bookmark{Connector: "mangahasu", MangaID: "https://mangahasu.me/book.html", Title: "bad imported title", Tags: []string{"Drama"}}
	if added, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one insert", added, err)
	}
	archivePath := filepath.Join(t.TempDir(), "chapter 1.cbz")
	if err := os.WriteFile(archivePath, []byte("archive fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	chapter := ExistingChapter{Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: "chapter 1 lang en", Title: "Chapter 1", Path: archivePath, PageCount: 4}
	if err := store.RecordDownloadedChapter(ctx, chapter); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordReadingProgressAtPage(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", chapter.TitleKey, chapter.Title, 3); err != nil {
		t.Fatal(err)
	}

	if err := store.UpdateBookmarkTitleIfExpected(ctx, bookmark.Connector, bookmark.MangaID, "unexpected title", "Correct Title"); err == nil {
		t.Fatal("UpdateBookmarkTitleIfExpected() accepted a stale expected title")
	}
	unchanged, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Title != bookmark.Title {
		t.Fatalf("stale update changed title to %q", unchanged.Title)
	}

	if err := store.UpdateBookmarkTitleIfExpected(ctx, bookmark.Connector, bookmark.MangaID, bookmark.Title, "Correct Title"); err != nil {
		t.Fatal(err)
	}
	updated, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "Correct Title" || !reflect.DeepEqual(updated.Tags, bookmark.Tags) {
		t.Fatalf("updated bookmark = title %q tags %v; want title %q tags %v", updated.Title, updated.Tags, "Correct Title", bookmark.Tags)
	}
	downloaded, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.TitleKey)
	if err != nil || downloaded.Path != chapter.Path || downloaded.PageCount != chapter.PageCount {
		t.Fatalf("downloaded chapter after title update = %+v, %v", downloaded, err)
	}
	progress, found, err := store.GetReadingProgress(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || !found || progress.ChapterTitle != chapter.Title || progress.Page != 3 || progress.Status != ReadingStatusStarted {
		t.Fatalf("reading progress after title update = %+v, found=%t, err=%v", progress, found, err)
	}
}
