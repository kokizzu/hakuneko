#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
source_png="$script_dir/../../res/logo_256.png"
output_ico="$script_dir/../svelte/src/assets/favicon.ico"
output_png="$script_dir/../svelte/src/assets/favicon.png"
temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/hakuneko-favicon.XXXXXX")
trap 'rm -rf "$temp_dir"' EXIT INT TERM

test -s "$source_png"
convert "$source_png" \
  -define icon:auto-resize=16,32,48 \
  "$temp_dir/favicon.ico"
cp -- "$source_png" "$temp_dir/favicon.png"

sizes=$(identify -format '%wx%h\n' "$temp_dir/favicon.ico")
for size in 16x16 32x32 48x48; do
  printf '%s\n' "$sizes" | grep -Fxq "$size"
done

mv -f -- "$temp_dir/favicon.png" "$output_png"
mv -f -- "$temp_dir/favicon.ico" "$output_ico"
printf 'Generated %s and %s from %s with ICO sizes: %s\n' "$output_ico" "$output_png" "$source_png" "$(printf '%s' "$sizes" | tr '\n' ' ')"
