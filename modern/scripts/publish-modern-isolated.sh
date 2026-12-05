#!/bin/sh
set -eu

mode=${1:-}
if [ "$#" -gt 0 ]; then
	shift
fi

set -- \
	GNUmakefile \
	Makefile \
	domain/connectors.go \
	domain/connectors_http_test.go \
	domain/scanner.go \
	domain/scanner_test.go \
	domain/connector_health_test.go \
	domain/legacy_sources.go \
	domain/legacy_sources_test.go \
	domain/mangafire.go \
	domain/mangafire_test.go \
	docs/screenshots/overview.png \
	model/store.go \
	model/store_test.go \
	model/connector_health_test.go \
	presentation/routes.go \
	presentation/routes_test.go \
	presentation/reader_test.go \
	svelte/src/views/Settings.svelte \
	svelte/src/views/Bookmarks.svelte \
	svelte/src/views/ConnectorHealth.svelte \
	svelte/src/views/Manga.svelte \
	svelte/src/views/Reader.svelte \
	svelte/src/pages/manga.html \
	svelte/src/pages/manga.js \
	svelte/src/pages/reader.html \
	svelte/src/pages/reader.js \
	svelte/src/app.css \
	svelte/build.mjs \
	cmd/check-connectors/main.go \
	make/check.mk \
	make/run.mk \
	make/publish-isolated.mk \
	scripts/run-web.sh \
	scripts/open-local-firefox.sh \
	scripts/inspect-running-status.mjs \
	scripts/inspect-mangadex-source.sh \
	scripts/inspect-user-bookmarks.mjs \
	scripts/worktree-status.sh \
	scripts/smoke-built-http.mjs \
	scripts/format-go.sh \
	scripts/check-connectors.sh \
	scripts/publish-modern-isolated.sh

set -- "$@" \
	README.md \
	conf/config.go \
	conf/config_test.go \
	cmd/hakuneko/main.go \
	cmd/hakuneko/main_test.go \
	svelte/src/views/Dashboard.svelte \
	scripts/verify-browser.mjs \
	scripts/inspect-auto-download.sh \
	scripts/inspect-user-upstream.sh \
	scripts/review-original-upstream.sh \
	scripts/publish-to-user-fork.sh

case "$mode" in
	stage)
		git add -- "$@"
		;;
	review)
		git diff --cached --check -- "$@"
		git diff --cached --stat -- "$@"
		git diff --cached -- "$@"
		;;
	commit)
		git commit --only -m "Add independent HakuNeko rate-limit scan window" -- "$@"
		;;
	*)
		printf 'usage: %s {stage|review|commit}\n' "$0" >&2
		exit 2
		;;
esac
