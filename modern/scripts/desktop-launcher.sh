#!/bin/sh
set -eu

MODERN_DIR=/home/kyz/go/src/hakuneko/modern
APP="$MODERN_DIR/build/hakuneko-go"
WEB="$MODERN_DIR/svelte/dist"
ADDRESS=127.0.0.1:4077
URL="http://$ADDRESS"

if ! command -v curl >/dev/null 2>&1; then
	printf '%s\n' 'HakuNeko Go needs curl to check its local server.' >&2
	exit 1
fi
if ! command -v xdg-open >/dev/null 2>&1; then
	printf '%s\n' 'HakuNeko Go needs xdg-open to open the local interface.' >&2
	exit 1
fi

if curl --fail --silent --show-error --connect-timeout 1 --max-time 2 --output /dev/null "$URL/api/status" 2>/dev/null; then
	exec xdg-open "$URL/"
fi

if [ ! -x "$APP" ] || [ ! -f "$WEB/index.html" ]; then
	printf '%s\n' 'HakuNeko Go is not built. Run make -C /home/kyz/go/src/hakuneko/modern build.' >&2
	exit 1
fi

(
	cd "$MODERN_DIR"
	HAKUNEKO_ADDR="$ADDRESS" HAKUNEKO_WEB_DIR="$WEB" nohup "$APP" >/dev/null 2>&1 </dev/null &
)

attempt=0
while [ "$attempt" -lt 40 ]; do
	if curl --fail --silent --show-error --connect-timeout 1 --max-time 2 --output /dev/null "$URL/api/status" 2>/dev/null; then
		exec xdg-open "$URL/"
	fi
	attempt=$((attempt + 1))
	sleep 0.5
done

printf '%s\n' 'HakuNeko Go did not start. Check the app database and port 4077.' >&2
exit 1
