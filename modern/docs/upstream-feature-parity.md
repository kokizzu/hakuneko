# Upstream interface feature coverage

This Go/Svelte app is compared with the [upstream interface guide](https://hakuneko.download/docs/interface/). It currently focuses on the bookmarked-manga workflow.

## Implemented in the Go/Svelte app

- Bookmarked manga library with scan status, source health history, and imported local chapter archives.
- Automatic first-run backfill and recurring checks for English and Indonesian chapters.
- Persistent queue with restart recovery, connector round-robin, live page progress, search, retry, and disk usage.
- Library chapter-file size, whole-filesystem used/free capacity, and per-title/per-connector download storage totals.
- Read-only SQLite and WAL size, per-table allocated size, and row-count reporting in Settings.
- Manga chapter totals, title/language/regular-expression filters, sorting, queue-all-matching, and a browser-persisted last-read marker.
- Live page preview for supported connectors and a downloaded-CBZ reader with page/chapter navigation, single-page or vertical reading, page sizing, and spacing controls.
- Connector retry cooldown and legacy bookmark import in Settings.

## Not yet ported

- Catalog search is available for 45 of the 66 registered connectors (verified live on 2026-12-13). The UI supports selecting multiple searchable sources, caches results in SQLite by source and query, and syncs each selected catalog. The other 21 indexed sources remain visible but unavailable in catalog search until their search adapters are implemented and verified.
- The separate offline-folder source browser. Existing downloads are indexed and shown under their matching bookmarks, but unbookmarked folders are not browsable as a source.
- Connector-specific login/settings and interactive browser verification for CAPTCHA or other site challenges.
- Anime episode discovery, video streaming, and anime downloads.
- The upstream project's full connector catalog. A site needs a Go adapter before the modern app can scan or preview it.

These gaps require connector and media workflows beyond the current manga chapter scanner. They are listed explicitly so the README does not imply full upstream parity.
## Newly covered source workflow

The Go app now exposes all 66 registered manga connectors in a searchable source directory, filters sources by tags, opens source websites, and accepts pasted manga URLs for bookmark import. Catalog search supports selecting multiple indexed sites at once, with a **Select all searchable (45)** action. Results are cached in SQLite per source and query, and explicit sync reports each source's outcome. Verified live-search adapters currently cover 45 connectors; the other 21 are visible but disabled until their search formats are verified.

## Remaining upstream features

- The original's complete catalog of more than a thousand website connectors has not been ported; the Go rewrite currently registers 66 manga sources.
- Offline-folder browsing for manga directories that are not already indexed as downloads/bookmarks is not implemented.
- Browser-based sign-in, CAPTCHA/Cloudflare interaction, and per-site credential settings are not implemented.
- Anime episode catalogs, video streaming, and player controls are not implemented in this manga-focused Go app.
- Live catalog search and cached synchronization are currently verified for 45 of the 66 registered sources; the other sources can be opened and their manga pages imported by URL but do not yet have verified search adapters.

These remaining gaps are described against the [upstream interface guide](https://hakuneko.download/docs/interface/).
