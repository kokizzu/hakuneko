package main

import "testing"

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
