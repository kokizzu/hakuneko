# HakuNeko Go + Svelte MPA

This Go service reads the existing HakuNeko bookmarks and settings without modifying them. It keeps its own SQLite library at `~/.local/share/hakuneko-go/library.sqlite` and indexes manga chapters already present in the configured download directory.

## Automatic chapter updates

The scanner starts when the app opens and repeats every 24 hours by default. It checks supported bookmarked manga for English and Indonesian chapters, downloads chapters added after the first scan as CBZ files, and skips chapters already downloaded. The first scan records each manga's current chapters as a baseline; it does not backfill older chapters automatically.

When every attempted manga on one connector fails to list chapters, that connector is skipped for 336 hours (14 days) before another retry. A successful chapter-list check prevents that cooldown. Set `HAKUNEKO_CONNECTOR_RETRY_HOURS` to change the delay; `0` disables connector cooldowns, while an invalid or negative value uses the 336-hour default. Scan progress reports how many bookmarks were deferred.

The dashboard shows scan progress and errors. Connector coverage is available from the small info icon beside **Automatic download**; hover or focus it to see the supported count and connectors that are not scanned yet. Use **Scan bookmarks now** to start an additional scan.

In **Bookmarks**, select a manga title to open its chapter list. Supported sources show their current chapters; downloaded chapters remain visible even when the source connector is unsupported or unavailable. Download an English or Indonesian chapter from that page, or select **Read** to open a downloaded CBZ in the built-in page reader. The reader supports previous/next buttons and the left/right or Page Up/Page Down keys. It reads image pages directly from the indexed archive without extracting the archive to disk.

The source pill in the library also shows connector history when available: `!` has one tooltip line per error category, and `✓` shows successful chapter-list checks. Each line contains the last local date and time, occurrence count, and error category or `OK`.

The download directory defaults to the legacy setting or `~/Documents/Mangas`. Set `HAKUNEKO_DOWNLOAD_DIR` to override it, including when no legacy settings file exists. Set `HAKUNEKO_SCAN_INTERVAL` to a duration of at least `1h` to change the recurring interval. Set `HAKUNEKO_AUTO_SCAN=false` to disable automatic scans.

## Build, test, and run

From this directory:

```sh
make build
make test
make verify-http
make verify-browser
```

`verify-http` checks the local endpoints using an isolated temporary library. `verify-browser` starts an isolated app with a temporary bookmark and CBZ, waits for its automatic startup scan, and checks the dashboard, library health indicators, chapter list, and reader in a headless Chromium/Chrome or Firefox browser available on `PATH`. It does not use the personal library or download directory.

Run `make web` to start the app locally at `http://127.0.0.1:4077`. The app serves its Svelte multi-page interface and uses the Go library database.

## Desktop launcher

Review the system paths with `make launcher-plan`, then run:

```sh
make launcher-apply
```

This rebuilds the app, installs the user launcher, preserves the original executable at `/usr/lib/hakuneko-desktop/hakuneko.codex-original-disabled` without execute permission, and redirects the existing desktop entry to the Go app. The Go app opens its local interface in the browser.

To restore the original desktop executable:

```sh
make launcher-rollback
```
