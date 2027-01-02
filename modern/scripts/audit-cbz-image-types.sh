#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

report=${1:-}
if [ -z "$report" ] || [ ! -f "$report" ]; then
	printf '%s\n' 'Usage: make audit-cbz-image-types CBZ_AUDIT_REPORT=/path/to/backfill-report.json' >&2
	exit 2
fi

jq -r '.errors[] | [.connector, .title, .path] | @tsv' "$report" |
while IFS="$(printf '\t')" read -r connector title archive; do
	[ -n "$archive" ] || continue
	printf 'ARCHIVE\t%s\t%s\t%s\n' "$connector" "$title" "$archive"
	if [ ! -f "$archive" ]; then
		printf 'MISSING\t%s\n' "$archive"
		continue
	fi
	if ! entries=$(unzip -Z -1 "$archive" 2>/dev/null); then
		printf 'ZIP_ERROR\t%s\n' "$archive"
		continue
	fi
	printf '%s\n' "$entries" |
	while IFS= read -r entry; do
		[ -n "$entry" ] || continue
		case "$entry" in */) continue ;; esac
		[ "$entry" = 'ComicInfo.xml' ] && continue
		# 7z's -spd switch disables wildcard matching. ZIP member names can
		# contain '[' and ']', and unzip otherwise treats them as patterns.
		mime=$(7z x -so -spd "$archive" "$entry" | file -b --mime-type -)
		printf '%s\t%s\n' "$mime" "$entry"
	done |
	awk -F '\t' '
		$1 ~ /^image\// { image_count++; types[$1]++; samples[$1] = $2; next }
		{ other_count++; types[$1]++; samples[$1] = $2 }
		END {
			printf "COUNTS\timage=%d\tother=%d\n", image_count, other_count
			for (mime in types) printf "TYPE\t%s\t%d\t%s\n", mime, types[mime], samples[mime]
		}' | sort
done
