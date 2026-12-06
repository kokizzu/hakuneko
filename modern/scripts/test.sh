#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
export GOCACHE="${GOCACHE:-/tmp/hakuneko-modern-go-cache}"
go test ./...
node --test svelte/src/lib/*.test.js scripts/*.test.mjs
