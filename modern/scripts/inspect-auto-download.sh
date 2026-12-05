#!/bin/sh
set -eu

printf '%s\n' '--- scan lifecycle and per-bookmark result handling ---'
sed -n '85,180p' domain/scanner.go
sed -n '179,264p' domain/scanner.go

printf '%s\n' '--- scanner test: baseline, new chapters, language filter, duplicate handling ---'
sed -n '39,130p' domain/scanner_test.go

printf '%s\n' '--- automatic startup and daily scheduling ---'
sed -n '17,94p' cmd/hakuneko/main.go

printf '%s\n' '--- isolated test/runtime configuration ---'
sed -n '1,160p' conf/config.go

printf '%s\n' '--- dashboard handling of empty-library summaries ---'
rg -n -C 5 'byConnector|downloadedChapters|scannerCoverage|supportedSources' svelte/src/views/Dashboard.svelte svelte/src/views/Bookmarks.svelte || true

printf '%s\n' '--- current modern app README ---'
sed -n '1,260p' README.md

printf '%s\n' '--- persisted chapter and scan error fields ---'
rg -n -C 4 'CREATE TABLE.*(chapters|scan_status)|func \(s \*Store\) (SaveChapter|ChapterState|ScanStatus)|failure|last_error' model/store.go || true

printf '%s\n' '--- library connector routes and views ---'
rg -n -C 4 'api/status|byConnector|sourceList|sourcePill|scannerCoverage' presentation/routes.go svelte/src/views/Dashboard.svelte svelte/src/views/Bookmarks.svelte || true
