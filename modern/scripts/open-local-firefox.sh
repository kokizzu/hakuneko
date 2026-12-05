#!/usr/bin/env sh
set -eu
exec firefox --new-tab "${HAKUNEKO_PREVIEW_URL:-http://127.0.0.1:4077/}"
