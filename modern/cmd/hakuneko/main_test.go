package main

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestListenForUIOnlyRequeuesInterruptedDownloadsAfterBinding(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", []byte(`[{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, "fixture", "alpha", "chapter-1", "Chapter 1", "en", "downloading", "", ""); err != nil {
		t.Fatal(err)
	}

	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := occupied.Addr().String()
	if _, err := listenForUIAndRecover(address, store); err == nil {
		_ = occupied.Close()
		t.Fatal("listenForUIAndRecover() succeeded while the address was occupied")
	}
	state, _, found, err := store.ChapterState(ctx, "fixture", "alpha", "chapter-1", "en")
	if err != nil {
		_ = occupied.Close()
		t.Fatal(err)
	}
	if !found || state != "downloading" {
		_ = occupied.Close()
		t.Fatalf("chapter state after bind failure = %q, found=%v; want downloading", state, found)
	}
	if err := occupied.Close(); err != nil {
		t.Fatal(err)
	}

	listener, err := listenForUIAndRecover(address, store)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	state, _, found, err = store.ChapterState(ctx, "fixture", "alpha", "chapter-1", "en")
	if err != nil {
		t.Fatal(err)
	}
	if !found || state != "queued" {
		t.Fatalf("chapter state after successful bind = %q, found=%v; want queued", state, found)
	}
}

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

func TestQueueWorkerEnabledDefaultAndOverride(t *testing.T) {
	for _, test := range []struct {
		value string
		want  bool
	}{
		{value: "", want: true},
		{value: "true", want: true},
		{value: "false", want: false},
		{value: " FALSE ", want: false},
	} {
		if got := queueWorkerEnabled(test.value); got != test.want {
			t.Errorf("queueWorkerEnabled(%q) = %v, want %v", test.value, got, test.want)
		}
	}
}
