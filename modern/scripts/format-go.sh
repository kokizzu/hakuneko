#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
gofmt -w ./cmd ./conf ./domain ./model ./presentation
