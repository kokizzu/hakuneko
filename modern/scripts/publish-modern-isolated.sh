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
	domain/legacy_sources.go \
	domain/legacy_sources_test.go \
	domain/mangafire.go \
	domain/mangafire_test.go \
	model/store.go \
	presentation/routes.go \
	svelte/src/views/Settings.svelte \
	cmd/check-connectors/main.go \
	make/check.mk \
	make/run.mk \
	make/publish-isolated.mk \
	scripts/run-web.sh \
	scripts/inspect-running-status.mjs \
	scripts/inspect-mangadex-source.sh \
	scripts/inspect-user-bookmarks.mjs \
	scripts/worktree-status.sh \
	scripts/smoke-built-http.mjs \
	scripts/check-connectors.sh \
	scripts/publish-modern-isolated.sh

set -- "$@" \
	README.md \
	conf/config.go \
	conf/config_test.go \
	cmd/hakuneko/main.go \
	cmd/hakuneko/main_test.go \
	svelte/src/views/Dashboard.svelte \
	scripts/inspect-auto-download.sh \
	scripts/inspect-user-upstream.sh \
	scripts/review-original-upstream.sh \
	scripts/publish-to-user-fork.sh \
	scripts/verify-browser.mjs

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
		git commit --only -m "Verify automatic HakuNeko chapter updates" -- "$@"
		;;
	*)
		printf 'usage: %s {stage|review|commit}\n' "$0" >&2
		exit 2
		;;
esac
