#!/bin/sh
set -eu

if [ "${1:-}" = legacy ]; then
	rg -n -C 6 'applicationUserDataDirectory' ../src/app/Configuration.js ../src/app/ElectronBootstrap.js
	rg -n -C 8 '_bookmarkOutputPath|saveBookmarks|loadBookmarks' ../src/web/mjs/engine/Storage.mjs
	rg -n -C 8 'bookmarkDirectory' ../src/web/mjs/engine/Settings.mjs
	rg -n -C 3 'BookmarkDownloadManager|bookmarkDownloadManager' ../src/web/mjs/HakuNeko.mjs
	rg -n -C 4 'bookmarkAutoDownload|bookmarkAutoDownloadInterval' ../src/web/mjs/engine/Settings.mjs
	exit 0
fi

if [ "${1:-}" = checker ]; then
	rg -n '^' cmd/check-connectors/main.go
	exit 0
fi

rg -n -C 20 \
	'func \(mangaDexConnector\) ListChapters|func \(mangaDexConnector\) ListPages|func fetchJSON|func fetchBytes' \
	domain/connectors.go

printf '\n--- connector registry ---\n'
rg -n -A 90 '^func NewConnectors' domain/connectors.go

printf '\n--- live source-check selection ---\n'
rg -n -C 2 'bookmark|Connector|connector|mangadex|mangahere|hentai2read' \
	cmd/check-connectors scripts/check-connectors.sh || true

printf '\n--- make targets ---\n'
rg -n '^[A-Za-z0-9_.%-]+:' Makefile make

printf '\n--- publishing rules ---\n'
rg -n '^' scripts/publish-modern.sh
