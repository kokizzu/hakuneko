#!/usr/bin/env sh
set -eu

address=${HAKUNEKO_ADDR:-127.0.0.1:4077}
unit=${HAKUNEKO_USER_UNIT:-hakuneko-go.service}
started_at=$(date --iso-8601=seconds)
probe="codex-http-log-$(date +%s)"

curl -fsS "http://$address/api/status?probe=$probe" >/dev/null
curl -fsS "http://$address/api/queue?probe=$probe" >/dev/null
curl -fsS "http://$address/?probe=$probe" >/dev/null
logs=$(journalctl --user --unit "$unit" --since "$started_at" --no-pager --output cat)

for endpoint in /api/status /api/queue; do
	if printf '%s\n' "$logs" | grep -F " | GET | $endpoint | " >/dev/null; then
		printf 'Found a realtime request log for %s.\n' "$endpoint" >&2
		exit 1
	fi
done
printf '%s\n' "$logs" | grep -F ' | GET | / | ' >/dev/null || {
	printf '%s\n' 'Missing indexer-style static-page request log.' >&2
	exit 1
}
case "$logs" in
*"$probe"*)
	printf '%s\n' 'HTTP log contains a query parameter.' >&2
	exit 1
	;;
esac

printf '%s\n' 'Verified /api/status and /api/queue are quiet per request, other request logs remain, and query parameters are omitted.'
