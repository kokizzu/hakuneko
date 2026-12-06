package model

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestConnectorRetryHoursSettingPersistsAndAdjustsActiveCooldowns(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if got, found, err := store.ConnectorRetryHours(ctx); err != nil || found || got != 0 {
		t.Fatalf("initial retry setting = %d, found=%v, err=%v; want no stored setting", got, found, err)
	}
	lastFailure := time.Now().UTC().Add(-time.Hour)
	if err := store.SetConnectorCooldown(ctx, "fixture", lastFailure.Add(14*24*time.Hour), "no such host"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetConnectorRetryHours(ctx, 24); err != nil {
		t.Fatal(err)
	}
	if got, found, err := store.ConnectorRetryHours(ctx); err != nil || !found || got != 24 {
		t.Fatalf("stored retry setting = %d, found=%v, err=%v; want 24", got, found, err)
	}
	cooldowns, err := store.ActiveConnectorCooldowns(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	wantUntil := time.Now().UTC().Add(24 * time.Hour)
	if got := cooldowns["fixture"]; got.IsZero() || got.Sub(wantUntil) > 2*time.Second || wantUntil.Sub(got) > 2*time.Second {
		t.Fatalf("adjusted cooldown = %v, want about %v", got, wantUntil)
	}
	if err := store.SetConnectorRetryHours(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got, found, err := store.ConnectorRetryHours(ctx); err != nil || !found || got != 0 {
		t.Fatalf("disabled retry setting = %d, found=%v, err=%v; want 0", got, found, err)
	}
	cooldowns, err = store.ActiveConnectorCooldowns(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(cooldowns) != 0 {
		t.Fatalf("cooldowns after disabling = %+v, want none", cooldowns)
	}
}

func TestMaxConcurrentDownloadsSettingPersistsAndValidates(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got, found, err := store.MaxConcurrentDownloads(ctx); err != nil || found || got != 0 {
		t.Fatalf("initial concurrency = %d, found=%v, err=%v; want no stored setting", got, found, err)
	}
	if err := store.SetMaxConcurrentDownloads(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if got, found, err := store.MaxConcurrentDownloads(ctx); err != nil || !found || got != 4 {
		t.Fatalf("stored concurrency = %d, found=%v, err=%v; want 4", got, found, err)
	}
	if err := store.SetMaxConcurrentDownloads(ctx, 0); err == nil {
		t.Fatal("SetMaxConcurrentDownloads(0) succeeded; want validation error")
	}
	if err := store.SetMaxConcurrentDownloads(ctx, 17); err == nil {
		t.Fatal("SetMaxConcurrentDownloads(17) succeeded; want validation error")
	}
}
