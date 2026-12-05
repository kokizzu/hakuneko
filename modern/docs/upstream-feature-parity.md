# Upstream interface feature coverage

This Go/Svelte app is compared with the [upstream interface guide](https://hakuneko.download/docs/interface/). It currently focuses on the bookmarked-manga workflow.

## Implemented in the Go/Svelte app

- Bookmarked manga library with scan status, source health history, and imported local chapter archives.
- Automatic first-run backfill and recurring checks for English and Indonesian chapters.
- Persistent queue with restart recovery, connector round-robin, live page progress, search, retry, and disk usage.
- Manga chapter totals, title/language/regular-expression filters, sorting, queue-all-matching, and a browser-persisted last-read marker.
- Live page preview for supported connectors and a downloaded-CBZ reader with page/chapter navigation, single-page or vertical reading, page sizing, and spacing controls.
- Connector retry cooldown and legacy bookmark import in Settings.

## Not yet ported

- Upstream's searchable manga catalog, source selector, source tag filters, and source manga-list synchronization. The Go app works from its imported bookmark library; it does not yet discover new titles from connector catalogs.
- The separate offline-folder source browser. Existing downloads are indexed and shown under their matching bookmarks, but unbookmarked folders are not browsable as a source.
- Connector-specific login/settings and interactive browser verification for CAPTCHA or other site challenges.
- Anime episode discovery, video streaming, and anime downloads.
- The upstream project's full connector catalog. A site needs a Go adapter before the modern app can scan or preview it.

These gaps require connector and media workflows beyond the current manga chapter scanner. They are listed explicitly so the README does not imply full upstream parity.
