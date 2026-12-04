#!/bin/sh
set -eu

ROOT=/home/kyz/go/src/hakuneko

usage() {
	printf '%s\n' 'Usage: publish-modern.sh stage|review|commit' >&2
	exit 2
}

assert_primary() {
	branch=$(git -C "$ROOT" branch --show-current)
	if [ "$branch" != master ]; then
		printf '%s\n' "Refusing repository mutation on non-primary branch: $branch" >&2
		exit 1
	fi
}

review_staged() {
	if git -C "$ROOT" diff --cached --quiet; then
		printf '%s\n' 'No staged changes to review.' >&2
		exit 1
	fi
	paths=$(git -C "$ROOT" diff --cached --name-only)
	for path in $paths; do
		case "$path" in
			modern/*) ;;
			*) printf '%s\n' "Refusing unrelated staged path: $path" >&2; exit 1 ;;
		esac
	done
	git -C "$ROOT" diff --cached --check
	git -C "$ROOT" diff --cached --stat
	git -C "$ROOT" diff --cached --name-status
}

stage() {
	assert_primary
	if ! git -C "$ROOT" diff --cached --quiet; then
		printf '%s\n' 'Refusing to stage while unrelated index changes are present.' >&2
		exit 1
	fi
	git -C "$ROOT" add -A -- modern
	git -C "$ROOT" add -f -- modern/svelte/package-lock.json
	review_staged
}

commit() {
	assert_primary
	review_staged
	git -C "$ROOT" commit -m 'Add Go and Svelte HakuNeko app'
}

[ "$#" -eq 1 ] || usage
case "$1" in
	stage) stage ;;
	review) assert_primary; review_staged ;;
	commit) commit ;;
	*) usage ;;
esac
