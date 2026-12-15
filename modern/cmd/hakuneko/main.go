package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
	"github.com/kokizzu/hakuneko-modern/presentation"
)

func main() {
	cfg, err := conf.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}
	store, err := model.Open(cfg.DatabasePath)
	if err != nil {
		slog.Error("open library database", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	library := domain.NewLibrary(store, cfg.LegacyBookmark)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	importReport, importErr := library.ImportLegacy(ctx)
	cancel()
	if importErr != nil && !errors.Is(importErr, os.ErrNotExist) {
		slog.Warn("initial bookmark import failed; local UI will still start", "error", importErr)
	} else if importErr == nil {
		slog.Info("legacy bookmarks imported", "count", importReport.Imported, "changed", importReport.Changed)
	}
	if importErr == nil {
		baselineCtx, baselineCancel := context.WithTimeout(context.Background(), 30*time.Second)
		if rekeyErr := library.RekeyDownloadedChapters(baselineCtx); rekeyErr != nil {
			slog.Warn("existing chapter key migration failed", "error", rekeyErr)
		}
		baseline, baselineErr := library.ImportExistingDownloads(baselineCtx, cfg.DownloadDir, cfg.UseSubdirectory, cfg.ChapterFormat)
		baselineCancel()
		if baselineErr != nil {
			slog.Warn("existing chapter baseline import failed", "error", baselineErr)
		} else {
			slog.Info("existing chapter baseline indexed", "paths", baseline.Files, "databaseRows", baseline.Rows, "invalidDirectoryRowsRemoved", baseline.InvalidDirectoryRowsRemoved)
		}
	}

	scanner := domain.NewScanner(store, cfg.DownloadDir, cfg.UseSubdirectory, cfg.ChapterFormat)
	if retryHours, found, settingErr := store.ConnectorRetryHours(context.Background()); settingErr != nil {
		slog.Warn("read connector retry setting", "error", settingErr)
	} else if found {
		cfg.ConnectorRetryHours = retryHours
	} else if settingErr := store.SetConnectorRetryHours(context.Background(), cfg.ConnectorRetryHours); settingErr != nil {
		slog.Warn("save default connector retry setting", "error", settingErr)
	}
	scanner.SetConnectorRetryDelay(time.Duration(cfg.ConnectorRetryHours) * time.Hour)
	if rateLimitHours, found, settingErr := store.RateLimitSkipHours(context.Background()); settingErr != nil {
		slog.Warn("read rate-limit skip setting", "error", settingErr)
	} else if found {
		cfg.RateLimitSkipHours = rateLimitHours
	} else if settingErr := store.SetRateLimitSkipHours(context.Background(), cfg.RateLimitSkipHours); settingErr != nil {
		slog.Warn("save default rate-limit skip setting", "error", settingErr)
	}
	scanner.SetRateLimitSkipDelay(time.Duration(cfg.RateLimitSkipHours) * time.Hour)
	if downloadLimit, found, settingErr := store.MaxConcurrentDownloads(context.Background()); settingErr != nil {
		slog.Warn("read maximum concurrent downloads setting", "error", settingErr)
	} else if found {
		if settingErr := scanner.SetMaxConcurrentDownloads(downloadLimit); settingErr != nil {
			slog.Warn("apply maximum concurrent downloads setting", "error", settingErr)
		}
	} else if settingErr := store.SetMaxConcurrentDownloads(context.Background(), model.DefaultMaxConcurrentDownloads); settingErr != nil {
		slog.Warn("save default maximum concurrent downloads setting", "error", settingErr)
	}
	server := presentation.New(store, library, scanner, cfg.WebDir, cfg.DatabasePath, cfg.DownloadDir)
	listener, err := listenForUIAndRecover(cfg.Address, store)
	if err != nil {
		slog.Error("listen for local UI", "error", err)
		os.Exit(1)
	}
	defer listener.Close()
	slog.Info("local UI listening", "address", cfg.Address, "database", cfg.DatabasePath, "legacyBookmarksReadOnly", cfg.LegacyBookmark)
	if !strings.EqualFold(os.Getenv("HAKUNEKO_AUTO_SCAN"), "false") {
		if started, startErr := scanner.Start(); startErr != nil {
			slog.Warn("start automatic bookmark scan", "error", startErr)
		} else if started {
			slog.Info("automatic bookmark scan started")
		}
		go runScanSchedule(context.Background(), scanner, scanInterval())
	} else {
		if queueWorkerEnabled(os.Getenv("HAKUNEKO_QUEUE_WORKER")) {
			scanner.StartQueueWorker()
		} else {
			slog.Info("download queue worker disabled")
		}
	}
	if err := server.App().Listener(listener); err != nil {
		slog.Error("serve local UI", "error", err)
		os.Exit(1)
	}
}

func queueWorkerEnabled(value string) bool {
	return !strings.EqualFold(strings.TrimSpace(value), "false")
}

func listenForUIAndRecover(address string, store *model.Store) (net.Listener, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	recoveryCtx, recoveryCancel := context.WithTimeout(context.Background(), 10*time.Second)
	requeued, err := store.RequeueInterruptedDownloads(recoveryCtx)
	recoveryCancel()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	if requeued > 0 {
		slog.Info("interrupted chapter downloads restored to queue", "count", requeued)
	}
	return listener, nil
}

func scanInterval() time.Duration {
	value := strings.TrimSpace(os.Getenv("HAKUNEKO_SCAN_INTERVAL"))
	if value == "" {
		return 24 * time.Hour
	}
	interval, err := time.ParseDuration(value)
	if err != nil || interval < time.Hour {
		slog.Warn("invalid HAKUNEKO_SCAN_INTERVAL; using 24h", "value", value)
		return 24 * time.Hour
	}
	return interval
}

func runScanSchedule(ctx context.Context, scanner *domain.Scanner, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			started, err := scanner.Start()
			if err != nil {
				slog.Warn("scheduled bookmark scan failed to start", "error", err)
			} else if started {
				slog.Info("scheduled bookmark scan started")
			}
		}
	}
}
