#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."

app_dir=$(pwd -P)
listener_pid() {
	ss -ltnp | awk '$4 == "127.0.0.1:4077" && match($0, /pid=[0-9]+/) { print substr($0, RSTART + 4, RLENGTH - 4) }'
}

pid=$(listener_pid)
if [ -n "$pid" ]; then
	command_line=$(ps -p "$pid" -o args=)
	process_dir=$(readlink "/proc/$pid/cwd")
	if [ "$command_line" != "./build/hakuneko-go" ] || [ "$process_dir" != "$app_dir" ]; then
		printf 'Refusing to stop unexpected process %s (%s) in %s\n' "$pid" "$command_line" "$process_dir" >&2
		exit 1
	fi
	kill -TERM "$pid"
	for attempt in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30 31 32 33 34 35 36 37 38 39 40 41 42 43 44 45 46 47 48 49 50; do
		pid=$(listener_pid)
		[ -z "$pid" ] && break
		sleep 0.2
	done
	if [ -n "$(listener_pid)" ]; then
		printf '%s\n' 'HakuNeko did not release 127.0.0.1:4077 after SIGTERM.' >&2
		exit 1
	fi
fi

exec sh ./scripts/run-web.sh
