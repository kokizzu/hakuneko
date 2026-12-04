#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
case "${1:-}" in
	'') go run ./cmd/check-connectors ;;
	all-sampled) HAKUNEKO_SOURCE=all HAKUNEKO_BOOKMARK_LIMIT=1 go run ./cmd/check-connectors ;;
	*) printf 'Usage: %s [all-sampled]\n' "$0" >&2; exit 2 ;;
esac
