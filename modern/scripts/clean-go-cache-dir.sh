#!/bin/sh
set -eu

mode=${1:-}
cache_dir=${2:-}

case "$mode" in
  plan|apply) ;;
  *) printf '%s\n' 'usage: clean-go-cache-dir.sh plan|apply /tmp/<cache-dir>' >&2; exit 2 ;;
esac

case "$cache_dir" in
  /tmp/hakuneko-*/go-cache|/tmp/codex-hakuneko-*/go-cache)
    parent=${cache_dir%/go-cache}
    case "${parent#/tmp/}" in
      */*) printf '%s\n' 'refusing cache path nested beyond the task directory' >&2; exit 2 ;;
    esac
    case "$parent" in
      /tmp/hakuneko-*|/tmp/codex-hakuneko-*) ;;
      *) printf '%s\n' 'refusing cache path outside the HakuNeko /tmp namespace' >&2; exit 2 ;;
    esac
    if [ -L "$parent" ] || [ ! -d "$parent" ]; then
      printf '%s\n' 'refusing missing or symlinked task directory' >&2
      exit 2
    fi
    ;;
  /tmp/hakuneko-*|/tmp/codex-hakuneko-*|/tmp/codex-go-build-hakuneko-*)
    case "${cache_dir#/tmp/}" in
      */*) printf '%s\n' 'refusing nested cache path' >&2; exit 2 ;;
    esac
    ;;
  *) printf '%s\n' 'refusing cache path outside the HakuNeko /tmp namespace' >&2; exit 2 ;;
esac

if [ -L "$cache_dir" ] || [ ! -d "$cache_dir" ]; then
  printf '%s\n' 'refusing missing or symlinked cache directory' >&2
  exit 2
fi

seen_readme=0
seen_trim=0
for entry in "$cache_dir"/* "$cache_dir"/.[!.]* "$cache_dir"/..?*; do
  if [ ! -e "$entry" ] && [ ! -L "$entry" ]; then
    continue
  fi
  if [ -L "$entry" ] || [ ! -f "$entry" ]; then
    printf 'refusing unexpected cache entry: %s\n' "$entry" >&2
    exit 2
  fi
  case "${entry##*/}" in
    README) seen_readme=1 ;;
    trim.txt) seen_trim=1 ;;
    *) printf 'refusing unexpected cache entry: %s\n' "$entry" >&2; exit 2 ;;
  esac
  printf '%s\n' "$entry"
done

if [ "$seen_readme" -ne 1 ] || [ "$seen_trim" -ne 1 ]; then
  printf '%s\n' 'refusing cache directory without exactly the Go marker files' >&2
  exit 2
fi

if [ "$mode" = plan ]; then
  printf 'Plan: remove marker-only Go cache directory %s\n' "$cache_dir"
  exit 0
fi

rm -- "$cache_dir/README" "$cache_dir/trim.txt"
rmdir -- "$cache_dir"
printf 'Removed marker-only Go cache directory %s\n' "$cache_dir"
