# HakuNeko Go + Svelte MPA

This Go service reads the existing HakuNeko bookmarks and settings without modifying them. It keeps its own SQLite library at `~/.local/share/hakuneko-go/library.sqlite` and indexes manga chapters already present in the configured download directory.

## Automatic chapter updates

The scanner starts when the app opens and repeats every 24 hours by default. It checks supported bookmarked manga for English and Indonesian chapters, downloads chapters added after the first scan as CBZ files, and skips chapters already downloaded. Failed downloads remain visible in scan status and are retried on later scans. The first scan records each manga's current chapters as a baseline; it does not backfill older chapters.

The dashboard shows scan progress, errors, and connector coverage. Use **Scan bookmarks now** to start an additional scan. Unsupported connector IDs are listed so they can be ported later.

The download directory defaults to the legacy setting or `~/Documents/Mangas`. Set `HAKUNEKO_DOWNLOAD_DIR` to override it, including when no legacy settings file exists. Set `HAKUNEKO_SCAN_INTERVAL` to a duration of at least `1h` to change the recurring interval. Set `HAKUNEKO_AUTO_SCAN=false` to disable automatic scans.

## Build, test, and run

From this directory:

```sh
make build
make test
make verify-http
make verify-browser
```

`verify-http` checks the local endpoints using an isolated temporary library. `verify-browser` starts an isolated app, waits for its automatic startup scan, and checks the dashboard and settings in a headless Chromium/Chrome or Firefox browser available on `PATH`. It does not use the personal library or download directory.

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
