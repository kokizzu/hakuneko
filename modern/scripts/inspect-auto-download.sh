#!/bin/sh
set -eu

printf '%s\n' '--- scan and download decision logic ---'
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
