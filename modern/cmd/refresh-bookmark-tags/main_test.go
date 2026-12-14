package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestWritePlanCanSelectOneBookmark(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	store, err := model.Open(filepath.Join(directory, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmarks := []model.Bookmark{
		{Connector: "mangaread", MangaID: "https://www.mangaread.org/manga/a/", Title: "A", Tags: []string{"Action"}},
		{Connector: "mangaread", MangaID: "https://www.mangaread.org/manga/b/", Title: "B", Tags: []string{"Drama"}},
	}
	if added, err := store.AddBookmarks(ctx, bookmarks); err != nil || added != len(bookmarks) {
		t.Fatalf("AddBookmarks() = %d, %v; want %d bookmarks", added, err, len(bookmarks))
	}

	planPath := filepath.Join(directory, "one-bookmark-plan.json")
	if err := writePlan(ctx, store, "fixture.sqlite", planPath, "mangaread", bookmarks[1].MangaID); err != nil {
		t.Fatal(err)
	}
	_, planned, err := readPlan(planPath, "mangaread")
	if err != nil {
		t.Fatal(err)
	}
	if len(planned.Items) != 1 || planned.Items[0].MangaID != bookmarks[1].MangaID || planned.Items[0].Title != bookmarks[1].Title {
		t.Fatalf("plan items = %+v; want only bookmark %q", planned.Items, bookmarks[1].MangaID)
	}
}

func TestValidatePlanAcceptsConnectorScopedItems(t *testing.T) {
	current := plan{
		Version:   1,
		Connector: "mangaread",
		Items: []planItem{
			{Connector: "mangaread", MangaID: "https://www.mangaread.org/manga/a/", Title: "A"},
			{Connector: "mangaread", MangaID: "https://www.mangaread.org/manga/b/", Title: "B"},
		},
	}
	if err := validatePlan(current, "mangaread"); err != nil {
		t.Fatalf("validatePlan() error = %v", err)
	}
}

func TestValidatePlanRejectsIdentityMismatchAndDuplicate(t *testing.T) {
	tests := []struct {
		name string
		plan plan
	}{
		{
			name: "item connector mismatch",
			plan: plan{Version: 1, Connector: "mangaread", Items: []planItem{{Connector: "mangakatana", MangaID: "id", Title: "Title"}}},
		},
		{
			name: "duplicate bookmark",
			plan: plan{Version: 1, Connector: "mangaread", Items: []planItem{
				{Connector: "mangaread", MangaID: "id", Title: "Title"},
				{Connector: "mangaread", MangaID: "id", Title: "Title"},
			}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validatePlan(test.plan, "mangaread"); err == nil {
				t.Fatal("validatePlan() unexpectedly succeeded")
			}
		})
	}
}

func TestValidatePlanRejectsUnexpectedConnector(t *testing.T) {
	current := plan{Version: 1, Connector: "mangaread"}
	if err := validatePlan(current, "mangakatana"); err == nil {
		t.Fatal("validatePlan() unexpectedly accepted the wrong connector")
	}
}
