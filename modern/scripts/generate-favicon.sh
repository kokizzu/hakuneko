#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
source_svg="$script_dir/../svelte/src/assets/favicon.svg"
output_ico="$script_dir/../svelte/src/assets/favicon.ico"
temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/hakuneko-favicon.XXXXXX")
trap 'rm -rf "$temp_dir"' EXIT INT TERM

inkscape "$source_svg" \
  --export-filename="$temp_dir/favicon.png" \
  --export-width=256 \
  --export-height=256
convert "$temp_dir/favicon.png" \
  -define icon:auto-resize=16,32,48 \
  "$temp_dir/favicon.ico"

sizes=$(identify -format '%wx%h\n' "$temp_dir/favicon.ico")
for size in 16x16 32x32 48x48; do
  printf '%s\n' "$sizes" | grep -Fxq "$size"
done

mv -f -- "$temp_dir/favicon.ico" "$output_ico"
printf 'Generated %s with sizes: %s\n' "$output_ico" "$(printf '%s' "$sizes" | tr '\n' ' ')"
