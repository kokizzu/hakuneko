# HakuNeko Go + Svelte MPA

The Go service imports the existing HakuNeko bookmarks and settings as read-only inputs, then writes its own SQLite state to `~/.local/share/hakuneko-go/library.sqlite`. It tracks chapters already present in the configured manga folder, scans bookmarked sources for English and Indonesian chapters at startup and every 24 hours, and stores new chapters as CBZ files.

The Svelte multi-page interface is served locally at `http://127.0.0.1:4077`. The dashboard shows scan progress and lists unsupported connector IDs. Current coverage is 1,494 of 1,507 bookmarks; Batoto, MangaFire, Hentai2Read, MangaKakalotFun, MangaNT, and Tsumino still need adapters.

## Build and inspect

From this directory:

```sh
make build
make web-check
```

`web-check` serves the interface on port 41877 with automatic scanning disabled. Run `make test` for the Go regression and connector fixtures, and `make verify-http` while the check server is running for the local endpoint smoke check.

## Desktop launcher

After reviewing `make launcher-plan`, run:

```sh
make launcher-apply
```

The target rebuilds the app, installs a small user launcher, preserves the current system binary at `/usr/lib/hakuneko-desktop/hakuneko.codex-original-disabled` without execute permission, then atomically redirects the existing system launcher to the Go app. The Go app opens its local MPA in the browser. It does not modify the legacy bookmark/settings files.

To restore the original desktop binary:

```sh
make launcher-rollback
```
