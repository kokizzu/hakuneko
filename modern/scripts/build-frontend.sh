#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
npm --prefix svelte run build
