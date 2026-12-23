# HakuNeko Go + Svelte MPA

This Go service reads the existing HakuNeko bookmarks and settings without modifying them. It keeps its own SQLite library at `~/.local/share/hakuneko-go/library.sqlite` and indexes manga chapters already present in the configured download directory.

## Automatic chapter updates

The scanner starts when the app opens and repeats every 24 hours by default. It checks supported bookmarked manga for English and Indonesian chapters and saves every chapter that is not already downloaded to a persistent SQLite queue. This includes chapters found on the first scan, so an existing bookmark library is backfilled automatically. Later scans add new chapters to the same queue; already downloaded chapters are skipped. A separate per-title rate-limit skip window defaults to 24 hours and avoids checking the same bookmarked title again inside that window. This count is reported separately from connector retry deferrals.

The queue worker resumes queued work after an app restart and restores interrupted downloads. It fills slots from connectors with the largest pending backlogs first, cycles connectors on ties, keeps at most one active chapter per connector, and sorts chapter numbers naturally (`1, 2, …, 10`). Each connector uses its own in-memory cookie jar. The Overview shows available download slots and queued title/chapter counts by connector, along with active manga/chapter progress, queued and failed totals, a searchable queue with retry actions, and storage used and available. It separates indexed manga-file size from whole-filesystem used/free capacity. Its expandable connector table lists bookmarked manga, downloaded titles and chapters, size in MB, each connector's share of library files, and an all-connectors total. Storage measurements refresh in the background so the last available totals stay visible while a large library is measured. The Bookmarks page shows downloaded chapter count and on-disk size per title. The Overview also reads persisted `downloading` queue rows so chapters remain identifiable when live page progress is unavailable. Repeated page-image-missing failures are merged into one connector error category with the latest timestamp and a total count; individual chapter failures stay searchable and retryable.

When every attempted manga on one connector fails to list chapters, that connector is skipped for 336 hours (14 days) before another retry. A successful chapter-list check prevents that cooldown. Set `HAKUNEKO_CONNECTOR_RETRY_HOURS` to change the delay; `0` disables connector cooldowns, while an invalid or negative value uses the 336-hour default. Scan progress reports how many bookmarks were deferred.

The dashboard shows scan progress and errors. Connector coverage is available from the small info icon beside **Automatic download**; hover or focus it to see the supported count and connectors that are not scanned yet. The queue table can search by title, chapter, source, language, or failure text. Use **Scan bookmarks now** to start an additional scan.

In **Bookmarks**, select a manga title to open its chapter list. Supported sources show their current chapters; downloaded chapters remain visible even when the source connector is unsupported or unavailable. Queued and currently downloading chapters are marked there and update without reloading the source. Filter by title, language, or regular expression; sort chapter titles; queue all matching downloads; or preview an available chapter before downloading it. Mark a chapter as the last read; that marker persists in the browser for the selected manga. The reader supports live source previews and downloaded CBZ files, previous/next page and chapter navigation, single-page or vertical scrolling, page sizing and spacing controls, and the left/right or Page Up/Page Down keys. Downloaded pages are read directly from the indexed archive without extracting it to disk.

Bookmarks with the same title after Unicode composition, case folding, and whitespace normalization appear as one title with all source editions retained as alternates. The primary source is selected from successful source history and its latest naturally sorted chapter; tags, downloaded chapters, storage usage, ratings, and reading state are aggregated while each source keeps its own identity. New archives use `download-root/<title>/<connector>/<source-hash>/<language>/<chapter>.cbz`, so alternate editions remain separate under the shared title directory.

To migrate existing archive paths, first build a durable plan and inspect its report:

```sh
make title-storage-plan TITLE_STORAGE_DOWNLOAD_ROOT=/path/to/Mangas
make title-storage-report TITLE_STORAGE_DOWNLOAD_ROOT=/path/to/Mangas
```

Keep the generated SQLite manifest so the operation can resume or roll back. Apply only after every planned path is accounted for; the apply target refuses blocked paths, checks that the running service uses the requested database and download directory, stops the user service, creates and integrity-checks the requested SQLite backup, migrates files and database references, verifies the result, and restarts the service. Pass a unique backup path on the largest suitable mounted volume:

```sh
make title-storage-apply TITLE_STORAGE_DOWNLOAD_ROOT=/path/to/Mangas TITLE_STORAGE_BACKUP=/path/to/backup/hakuneko-before-title-storage.sqlite
```

`make title-storage-verify` checks the persisted manifest against the library and files. `make title-storage-rollback` requires a verified migration and creates a separate pre-rollback database backup before restoring exact original paths. Both operations restart the user service and verify its configured paths.

## Library database backups

The `backup-rating-library`, `backfill-reading-history-apply`, and `import-manga-ratings` targets default to `/media/kyz/wd12tbA/idxbackup/hakuneko/_dbBackup` on the mounted ext4 backup volume. Their prerequisite path checks confirm the destination is on `/media/kyz/wd12tbA` before writing.

The source pill in the library also shows connector history when available: `!` has one tooltip line per error category, and `✓` shows successful chapter-list checks. Each line contains the last local date and time, occurrence count, and error category or `OK`.

The **Bookmarks** page includes a filterable directory of all indexed connectors, with language tags and source links. Paste one or more manga URLs from a registered source to add each title once and start an automatic scan. Catalog search has a persistent multi-select picker listing indexed sites. Select any combination of currently searchable adapters, or use **Select all searchable**. Results are cached in SQLite per site and query. Indexed sources without a verified catalog-search adapter remain visible but disabled until their adapter is implemented and verified or the site is accessible.

To inspect a Telegram or HTML link export before importing it, run `make plan-bookmark-links LINK_FILE=/path/to/links.txt LINK_PLAN=/tmp/bookmark-link-plan.json`. The plan deduplicates URLs, sorts hosts, and separates supported title pages, chapter links, likely manga hosts without connectors, and unrelated links. It does not change the source file or library.

To remove a failing source bookmark while keeping its downloaded files and complete reading position, use `make detach-bookmarks-plan BOOKMARK_DETACH_INPUT=... BOOKMARK_DETACH_PLAN=...`, review the exact file list, then apply with `make detach-bookmarks-apply BOOKMARK_DETACH_PLAN=...`. The deletion ledger keeps the old source from being imported or queued again.

The download directory defaults to the legacy setting or `~/Documents/Mangas`. Set `HAKUNEKO_DOWNLOAD_DIR` to override it, including when no legacy settings file exists. Set `HAKUNEKO_SCAN_INTERVAL` to a duration of at least `1h` to change the recurring interval. Set `HAKUNEKO_AUTO_SCAN=false` to disable automatic scans.

For queue maintenance, `make web-restart HAKUNEKO_AUTO_SCAN=false HAKUNEKO_QUEUE_WORKER=false` starts the UI without scanning or starting downloads. The queue worker defaults to enabled when automatic scanning is disabled; normal starts keep both automatic scanning and the worker enabled.

## Build, test, and run

From this directory:

```sh
make build
make test
make verify-http
make verify-browser
```

`verify-http` checks the local endpoints using an isolated temporary library. `verify-browser` starts an isolated app with a temporary bookmark and CBZ, waits for its automatic startup scan, and checks the dashboard, library health indicators, chapter list, and reader in a headless Chromium/Chrome or Firefox browser available on `PATH`. It does not use the personal library or download directory.

![Overview page with source health and queued chapter counts](docs/screenshots/overview.png)

The screenshots are captured from the current Go/Svelte app with an isolated sample library, so they show the shipped interface without exposing the personal library. The Overview shows live page progress, the searchable persistent queue, retryable failures, disk free space, and scan totals. Source coverage summarizes connectors as broken only, both successful and broken, successful only, or never checked.

The manga page reports downloaded, total, and not-downloaded chapter counts. It keeps a separate SQLite cache of the last successful source chapter list, so previously known chapters remain visible when a connector is temporarily unavailable; cached-only chapters are not queued until the live source can be checked again. Existing downloads are indexed on startup and used to avoid duplicate queue entries.

![Manga page with compact chapter rows, availability, and read/download actions](docs/screenshots/manga.png)

Settings exposes independent scan and download controls. The connector retry cooldown defaults to 336 hours (14 days); setting it to 0 disables the connector-wide cooldown. Changing this value also adjusts active connector cooldowns. The per-title rate-limit skip window defaults to 24 hours; setting it to 0 checks every supported title on each scan. Maximum concurrent chapter downloads defaults to 16 and accepts 1–16; the number of eligible distinct connectors can keep actual activity below that limit. MangaDex API requests are spaced to stay below its [documented minimum global rate](https://api.mangadex.org/docs/rate-limits/), and a 429 response pauses later API requests until its rate-limit reset or `Retry-After` time; other sources and the download concurrency setting are unaffected. The Overview reports rate-limit skips separately from retry-deferred bookmarks. A read-only database report shows the SQLite file and WAL sizes, plus each table's row count and allocated table/index page size.

To review all recorded connector error categories for a running local app, run `make report-connector-errors`.

For a comparison with the original interface and the remaining Go rewrite gaps, see [upstream feature coverage](docs/upstream-feature-parity.md).

Run `make web` to start the app locally at `http://127.0.0.1:4077`. The app serves its Svelte multi-page interface and uses the Go library database.

## User systemd service

The persistent user service runs `~/go/bin/hakuneko-go` with its working directory set to this `modern` directory, so relative web assets resolve from `svelte/dist`. It explicitly uses `~/.local/share/hakuneko-go/library.sqlite` and loads the download directory from the existing legacy settings file, matching the current app configuration. Preview and validate the configured paths with `make user-service-plan` and `make user-service-check`. `make user-service-stage` builds the app, installs the binary and unit, and validates the unit without interrupting the current server. Then `make user-service-install` verifies the existing server's database and download paths, switches it to the user unit, and enables the service at login. It refuses to stop a listener that does not look like HakuNeko. Verify the installed service and paths with `make user-service-verify`.

Control it as the normal user without `sudo`:

```sh
systemctl --user start hakuneko-go.service
systemctl --user stop hakuneko-go.service
systemctl --user restart hakuneko-go.service
```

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
