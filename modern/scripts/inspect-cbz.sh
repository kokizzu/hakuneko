#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."

archive=${1:-}
entry=${2:-}
pattern=${3:-}
if [ -z "$archive" ]; then
	printf '%s\n' 'Usage: make inspect-cbz ARCHIVE=/path/to/chapter.cbz' >&2
	exit 2
fi
if [ ! -f "$archive" ]; then
	printf 'Archive not found: %s\n' "$archive" >&2
	exit 1
fi

if [ -n "$entry" ]; then
	if [ -n "$pattern" ]; then
		unzip -p "$archive" "$entry" | rg -n -i "$pattern" | sed -n '1,60p'
	else
		unzip -p "$archive" "$entry" | sed -n '1,30p'
	fi
else
	unzip -l "$archive" | sed -n '1,45p'
fi
