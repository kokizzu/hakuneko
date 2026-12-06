package model

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestConnectorOutcomesAggregateAndCooldownExpires(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	for range 2 {
		if err := store.RecordConnectorOutcome(ctx, "fixture", "error", "HTTP status 404"); err != nil {
			t.Fatal(err)
		}
	}
	for _, category := range []string{"100", "101"} {
		if err := store.RecordConnectorOutcome(ctx, "fixture", "error", category); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordConnectorOutcome(ctx, "fixture", "ok", "OK"); err != nil {
		t.Fatal(err)
	}
	outcomes, err := store.ConnectorOutcomes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 3 {
		t.Fatalf("outcome rows = %d, want 3: %+v", len(outcomes), outcomes)
	}
	var httpError, legacyError, success *ConnectorOutcome
	for index := range outcomes {
		switch outcomes[index].Category {
		case "404":
			httpError = &outcomes[index]
		case "legacy numeric error (pre-fix)":
			legacyError = &outcomes[index]
		case "OK":
			success = &outcomes[index]
		}
	}
	if httpError == nil || httpError.Count != 2 || httpError.LastAt.IsZero() {
		t.Fatalf("aggregated HTTP error = %+v, want 404 x2", httpError)
	}
	if legacyError == nil || legacyError.Count != 2 || legacyError.LastAt.IsZero() {
		t.Fatalf("legacy numeric errors = %+v, want one merged legacy category with count 2", legacyError)
	}
	if success == nil || success.Outcome != "ok" || success.Count != 1 {
		t.Fatalf("success = %+v, want OK x1", success)
	}
	for _, chapter := range []string{"ch.123", "Chapter 456"} {
		if err := store.RecordConnectorOutcome(ctx, "fixture", "error", "no page images found for "+chapter); err != nil {
			t.Fatal(err)
		}
	}
	outcomes, err = store.ConnectorOutcomes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pageImageErrors := 0
	for _, outcome := range outcomes {
		if outcome.Category == "no page images found" {
			pageImageErrors++
			if outcome.Count != 2 || outcome.LastAt.IsZero() {
				t.Fatalf("merged no-page-image errors = %+v, want latest occurrence and count 2", outcome)
			}
		}
	}
	if pageImageErrors != 1 {
		t.Fatalf("no-page-image error categories = %d, want one merged category: %+v", pageImageErrors, outcomes)
	}

	now := time.Now().UTC().Truncate(time.Second)
	until := now.Add(14 * 24 * time.Hour)
	if err := store.SetConnectorCooldown(ctx, "fixture", until, "404"); err != nil {
		t.Fatal(err)
	}
	cooldowns, err := store.ActiveConnectorCooldowns(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := cooldowns["fixture"]; !got.Equal(until) {
		t.Fatalf("cooldown until = %v, want %v", got, until)
	}
	cooldowns, err = store.ActiveConnectorCooldowns(ctx, until)
	if err != nil {
		t.Fatal(err)
	}
	if _, active := cooldowns["fixture"]; active {
		t.Fatalf("cooldown remained active at its expiry: %v", cooldowns)
	}
	if err := store.ClearConnectorCooldown(ctx, "fixture"); err != nil {
		t.Fatal(err)
	}
}

func TestScanStatusPersistsDeferredCount(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	status := ScanStatus{State: "complete", Total: 8, Deferred: 3}
	if err := store.SaveScanStatus(ctx, status); err != nil {
		t.Fatal(err)
	}
	got, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Deferred != 3 {
		t.Fatalf("deferred count = %d, want 3", got.Deferred)
	}
}
