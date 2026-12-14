package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRunImportsVerifiedRatingsOnlyWithDeployedSchemaAndValidBackup(t *testing.T) {
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookmarks(context.Background(), []model.Bookmark{{Connector: "fixture", MangaID: "one", Title: "Verified Manga"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	backupPath := filepath.Join(root, "backup", "library.sqlite")
	if _, err := createVerifiedBackup(databasePath, backupPath); err != nil {
		t.Fatal(err)
	}
	csvPath := filepath.Join(root, "partial.csv")
	csv := "Original line,Original title,MAL score / 10,AniList score / 10,Matched catalog title,MAL rating count (if reported),Match status,Source URL\n" +
		"1,Verified Manga,8.75,,Verified Manga,500,Verified,https://example.com/source\n" +
		"2,Uncertain Manga,9.99,,Uncertain Manga,100,Candidate: unsure,https://example.com/uncertain\n"
	if err := os.WriteFile(csvPath, []byte(csv), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(databasePath, backupPath, csvPath, false); err != nil {
		t.Fatal(err)
	}
	store, err = model.OpenExisting(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmarks, total, err := store.ListBookmarks(context.Background(), "", "", 10, 0)
	if err != nil || total != 1 || len(bookmarks) != 1 {
		t.Fatalf("bookmarks = %d rows/%d total err=%v", len(bookmarks), total, err)
	}
	if bookmarks[0].Rating == nil || *bookmarks[0].Rating != 8.75 {
		t.Fatalf("verified rating was not imported: %+v", bookmarks[0])
	}
}

func TestVerifyMangaRatingSchemaRejectsPreMigrationDatabase(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "old.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := verifyMangaRatingSchema(databasePath); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(t.TempDir(), "no-rating-table.sqlite")
	db, err := sql.Open("sqlite", missing)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE bookmarks(connector TEXT, manga_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := verifyMangaRatingSchema(missing); err == nil || !strings.Contains(err.Error(), "manga_ratings") {
		t.Fatalf("verifyMangaRatingSchema() = %v; want missing rating schema error", err)
	}
}
