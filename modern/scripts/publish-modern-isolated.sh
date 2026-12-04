#!/bin/sh
set -eu

mode=${1:-}
if [ "$#" -gt 0 ]; then
	shift
fi

set -- \
	Makefile \
	domain/connectors.go \
	domain/scanner.go \
	domain/legacy_sources.go \
	domain/legacy_sources_test.go \
	domain/mangafire.go \
	domain/mangafire_test.go \
	cmd/check-connectors/main.go \
	make/check.mk \
	make/run.mk \
	make/publish-isolated.mk \
	scripts/run-web.sh \
	scripts/smoke-built-http.mjs \
	scripts/check-connectors.sh \
	scripts/publish-modern-isolated.sh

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
		git commit --only -m "Add Go manga source connectors" -- "$@"
		;;
	*)
		printf 'usage: %s {stage|review|commit}\n' "$0" >&2
		exit 2
		;;
esac
