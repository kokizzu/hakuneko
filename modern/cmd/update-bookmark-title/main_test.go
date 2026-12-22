package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRunPlansThenAppliesExactTitleCorrection(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	bookmark := model.Bookmark{Connector: "mangahasu", MangaID: "https://mangahasu.me/book.html", Title: "bad imported title", Tags: []string{"Drama"}}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one insert", added, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	args := []string{
		"--database", databasePath,
		"--connector", bookmark.Connector,
		"--manga-id", bookmark.MangaID,
		"--expected-title", bookmark.Title,
		"--title", "An Older Guy's VR First Love",
	}
	var output bytes.Buffer
	if err := run(args, &output); err != nil {
		t.Fatal(err)
	}
	var planned correctionReport
	if err := json.Unmarshal(output.Bytes(), &planned); err != nil {
		t.Fatal(err)
	}
	if planned.Applied || planned.CurrentTitle != bookmark.Title || planned.NewTitle != "An Older Guy's VR First Love" {
		t.Fatalf("plan report = %+v", planned)
	}

	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || current.Title != bookmark.Title {
		t.Fatalf("read-only plan changed title: bookmark=%+v err=%v", current, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	output.Reset()
	if err := run(append(args, "--apply"), &output); err != nil {
		t.Fatal(err)
	}
	var applied correctionReport
	if err := json.Unmarshal(output.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if !applied.Applied || applied.CurrentTitle != "An Older Guy's VR First Love" {
		t.Fatalf("apply report = %+v", applied)
	}
	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	current, err = store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil || current.Title != "An Older Guy's VR First Love" || len(current.Tags) != 1 || current.Tags[0] != "Drama" {
		t.Fatalf("corrected bookmark = %+v err=%v", current, err)
	}

	output.Reset()
	if err := run(append(args, "--apply"), &output); err == nil {
		t.Fatal("stale expected title was accepted")
	}
}
