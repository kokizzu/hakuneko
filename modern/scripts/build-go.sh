#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
export GOCACHE="${GOCACHE:-/tmp/hakuneko-modern-go-cache}"
mkdir -p build
go build -o build/hakuneko-go ./cmd/hakuneko
