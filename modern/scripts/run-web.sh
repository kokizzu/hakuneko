#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
APP=./build/hakuneko-go
if [ ! -x "$APP" ]; then
	printf '%s\n' 'HakuNeko Go is not built. Run make build first.' >&2
	exit 1
fi
exec "$APP"
