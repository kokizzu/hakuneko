#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."

archive=${1:-}
entry=${2:-}
output=${3:-}
if [ -z "$archive" ] || [ -z "$entry" ] || [ -z "$output" ]; then
	printf '%s\n' 'Usage: make extract-cbz-entry ARCHIVE=/path/file.cbz ENTRY=page.jpg CBZ_OUTPUT=/tmp/hakuneko-ad-review-.../page.jpg' >&2
	exit 2
fi
if [ ! -f "$archive" ]; then
	printf 'Archive not found: %s\n' "$archive" >&2
	exit 1
fi

output_dir=$(dirname "$output")
resolved_output_dir=$(realpath "$output_dir")
case "$resolved_output_dir" in
	/tmp/hakuneko-ad-review-*) ;;
	*) printf '%s\n' 'CBZ_OUTPUT must be inside a private /tmp/hakuneko-ad-review-* directory' >&2; exit 2 ;;
esac
if [ -e "$output" ]; then
	printf 'Refusing to overwrite existing output: %s\n' "$output" >&2
	exit 1
fi

temporary=$(mktemp "$resolved_output_dir/.cbz-entry.XXXXXX")
trap 'rm -f "$temporary"' EXIT HUP INT TERM
unzip -p "$archive" "$entry" > "$temporary"
if [ ! -s "$temporary" ]; then
	printf 'Archive entry is empty: %s\n' "$entry" >&2
	exit 1
fi
mv -- "$temporary" "$output"
trap - EXIT HUP INT TERM
printf 'Extracted %s (%s bytes) to %s\n' "$entry" "$(wc -c < "$output" | tr -d ' ')" "$output"
