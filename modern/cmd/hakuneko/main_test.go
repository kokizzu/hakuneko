package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRunScanScheduleStartsScansAndStopsWithContext(t *testing.T) {
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	scanner := domain.NewScanner(store, t.TempDir(), false, ".cbz")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runScanSchedule(ctx, scanner, 10*time.Millisecond)
		close(done)
	}()

	deadline := time.After(2 * time.Second)
	for {
		status, statusErr := store.ScanStatus(context.Background())
		if statusErr != nil {
			cancel()
			<-done
			t.Fatal(statusErr)
		}
		if status.State == "complete" {
			break
		}
		select {
		case <-deadline:
			cancel()
			<-done
			t.Fatalf("scheduled scan did not complete; last status: %+v", status)
		case <-done:
			t.Fatal("schedule exited before starting a scan")
		case <-time.After(5 * time.Millisecond):
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("schedule did not stop after context cancellation")
	}
}

func TestScanIntervalDefaultAndOverride(t *testing.T) {
	t.Setenv("HAKUNEKO_SCAN_INTERVAL", "")
	if got := scanInterval(); got != 24*time.Hour {
		t.Fatalf("default scan interval = %s, want 24h", got)
	}
	t.Setenv("HAKUNEKO_SCAN_INTERVAL", "2h")
	if got := scanInterval(); got != 2*time.Hour {
		t.Fatalf("configured scan interval = %s, want 2h", got)
	}
}
