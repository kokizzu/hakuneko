#!/usr/bin/env sh
set -eu

mode=${1:-plan}
app_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
source_binary=$app_dir/build/hakuneko-go
unit_source=$app_dir/systemd/hakuneko-go.service
binary_target=$HOME/go/bin/hakuneko-go
unit_dir=$HOME/.config/systemd/user
unit_target=$unit_dir/hakuneko-go.service
data_dir=$HOME/.local/share/hakuneko-go
database=$data_dir/library.sqlite
legacy_settings=$HOME/.config/hakuneko-desktop/hakuneko.settings
download_dir=$HOME/Documents/Mangas
if [ -r "$legacy_settings" ]; then
	configured_download_dir=$(jq -r '.baseDirectory // empty' "$legacy_settings")
	if [ -n "$configured_download_dir" ]; then
		download_dir=$configured_download_dir
	fi
fi
web_dir=$app_dir/svelte/dist
address=127.0.0.1:4077
unit=hakuneko-go.service
readiness_attempt_limit=90

is_hakuneko_unit() {
	grep -Fqx 'Description=HakuNeko Go manga library' "$1" &&
	grep -Fqx 'WorkingDirectory=%h/go/src/hakuneko/modern' "$1" &&
	grep -Fqx 'ExecStart=%h/go/bin/hakuneko-go' "$1"
}

is_hakuneko_executable() {
	case "$1" in
		*/hakuneko-go|*/hakuneko-go\ \(deleted\)) return 0 ;;
		*) return 1 ;;
	esac
}

listener_pid() {
	ss -ltnp | awk '$4 == "127.0.0.1:4077" && match($0, /pid=[0-9]+/) { print substr($0, RSTART + 4, RLENGTH - 4); exit }'
}

verify_live_paths() {
	response=$(curl -fsS "http://$address/api/status")
	reported_database=$(printf '%s' "$response" | jq -er '.database')
	reported_download_dir=$(printf '%s' "$response" | jq -er '.downloadDirectory')
	if [ "$reported_database" != "$database" ]; then
		printf 'Refusing to switch: running service uses database %s, expected %s\n' "$reported_database" "$database" >&2
		exit 1
	fi
	if [ "$reported_download_dir" != "$download_dir" ]; then
		printf 'Refusing to switch: running service uses download directory %s, expected %s\n' "$reported_download_dir" "$download_dir" >&2
		exit 1
	fi
}

verify_service_paths() {
	response=$(curl -fsS "http://$address/api/status")
	reported_database=$(printf '%s' "$response" | jq -er '.database')
	reported_download_dir=$(printf '%s' "$response" | jq -er '.downloadDirectory')
	if [ "$reported_database" != "$database" ] || [ "$reported_download_dir" != "$download_dir" ]; then
		printf 'Live path mismatch: database=%s downloads=%s\n' "$reported_database" "$reported_download_dir" >&2
		exit 1
	fi
}

stage_service() {
	if [ ! -x "$source_binary" ]; then
		printf '%s\n' 'Missing build artifact; run make build first.' >&2
		exit 1
	fi
	if [ ! -d "$download_dir" ] || [ ! -w "$download_dir" ]; then
		printf 'Download directory is missing or not writable by %s: %s\n' "$USER" "$download_dir" >&2
		exit 1
	fi
	if [ ! -d "$web_dir" ] || [ ! -r "$web_dir/index.html" ]; then
		printf 'Built web assets are missing: %s\n' "$web_dir" >&2
		exit 1
	fi
	if [ -e "$unit_target" ] && ! cmp -s "$unit_source" "$unit_target" && ! is_hakuneko_unit "$unit_target"; then
		printf 'Refusing to overwrite a different user unit: %s\n' "$unit_target" >&2
		exit 1
	fi
	mkdir -p "$HOME/go/bin" "$unit_dir"
	install -m 0755 "$source_binary" "$binary_target"
	install -m 0644 "$unit_source" "$unit_target"
	systemd-analyze --user verify "$unit_target"
	systemctl --user daemon-reload
	printf 'Staged %s and %s. The running HakuNeko process was not interrupted.\n' "$binary_target" "$unit_target"
}

activate_service() {
	if [ ! -x "$binary_target" ]; then
		printf 'Installed binary is missing: %s; run make user-service-stage first.\n' "$binary_target" >&2
		exit 1
	fi
	if ! cmp -s "$unit_source" "$unit_target"; then
		printf 'Installed unit differs from source: %s; run make user-service-stage first.\n' "$unit_target" >&2
		exit 1
	fi
	systemd-analyze --user verify "$unit_target"
	systemctl --user daemon-reload
	if systemctl --user is-active --quiet "$unit"; then
		verify_live_paths
		systemctl --user restart "$unit"
	else
		pid=$(listener_pid)
		if [ -n "$pid" ]; then
			verify_live_paths
			command_line=$(ps -p "$pid" -o args=)
			executable=$(readlink "/proc/$pid/exe")
			process_dir=$(readlink "/proc/$pid/cwd")
			case "$command_line" in
				'./build/hakuneko-go'|*/build/hakuneko-go) ;;
				*) printf 'Refusing to stop port owner %s with unexpected command: %s\n' "$pid" "$command_line" >&2; exit 1 ;;
			esac
			if ! is_hakuneko_executable "$executable"; then
				printf 'Refusing to stop port owner %s; executable is %s\n' "$pid" "$executable" >&2
				exit 1
			fi
			printf 'Switching live HakuNeko process from %s to the user unit; database and download paths were verified.\n' "$process_dir"
			kill -TERM "$pid"
			attempt=0
			while [ "$attempt" -lt 50 ] && [ -n "$(listener_pid)" ]; do
				sleep 0.2
				attempt=$((attempt + 1))
			done
			if [ -n "$(listener_pid)" ]; then
				printf '%s\n' 'HakuNeko did not release port 4077; the user unit was not started.' >&2
				exit 1
			fi
		fi
		systemctl --user enable "$unit"
		systemctl --user start "$unit"
	fi
	attempt=0
	until curl -fsS "http://$address/api/status" >/dev/null; do
		attempt=$((attempt + 1))
		if [ "$attempt" -ge "$readiness_attempt_limit" ]; then
			printf '%s\n' 'The user service did not become ready on 127.0.0.1:4077.' >&2
			systemctl --user --no-pager status "$unit" >&2 || true
			exit 1
		fi
		sleep 1
	done
	verify_service_paths
	systemctl --user is-active --quiet "$unit"
	printf 'Installed, enabled, and running %s as user %s.\n' "$unit" "$USER"
	printf 'Control it without sudo: systemctl --user {start|stop|restart} %s\n' "$unit"
}

case "$mode" in
	check)
		if [ "$readiness_attempt_limit" -lt 60 ]; then
			printf 'Readiness wait is too short for the configured mount pre-start: %s seconds\n' "$readiness_attempt_limit" >&2
			exit 1
		fi
		is_hakuneko_executable '/tmp/modern/build/hakuneko-go' || { printf '%s\n' 'live executable fixture did not match'; exit 1; }
		is_hakuneko_executable '/tmp/modern/build/hakuneko-go (deleted)' || { printf '%s\n' 'deleted executable fixture did not match'; exit 1; }
		if is_hakuneko_executable '/tmp/modern/build/hakuneko-go-other'; then
			printf '%s\n' 'unrelated executable fixture matched' >&2
			exit 1
		fi
		printf '%s\n' 'HakuNeko executable identity checks passed, including a deleted running binary.'
		;;
	plan)
		printf '%s\n' "Source checkout: $app_dir" "Build artifact: $source_binary" "Installed binary: $binary_target" "User unit: $unit_target" "Working directory: $app_dir" "Database: $database" "Downloads: $download_dir" "Web assets: $web_dir" "Address: $address"
		if [ -e "$unit_target" ]; then
			if is_hakuneko_unit "$unit_target"; then
				printf '%s\n' 'The existing user unit is a HakuNeko unit and can be updated.'
			else
				printf '%s\n' 'A different user unit is present; install will refuse to overwrite it.'
			fi
		else
			printf '%s\n' 'No existing user unit will be overwritten.'
		fi
		if [ -x "$source_binary" ]; then
			printf '%s\n' 'Build artifact exists.'
		else
			printf '%s\n' 'Build artifact is missing; user-service-install builds it first.'
		fi
		;;
	stage)
		stage_service
		;;
	activate)
		activate_service
		;;
	install)
		stage_service
		activate_service
		;;
	verify)
		[ -x "$binary_target" ] || { printf 'Installed binary is missing: %s\n' "$binary_target" >&2; exit 1; }
		cmp -s "$unit_source" "$unit_target" || { printf 'Installed unit differs from source: %s\n' "$unit_target" >&2; exit 1; }
		systemd-analyze --user verify "$unit_target"
		systemctl --user is-enabled --quiet "$unit"
		systemctl --user is-active --quiet "$unit"
		verify_service_paths
		systemctl --user show "$unit" --property=MainPID --property=ExecStart --property=WorkingDirectory --property=ActiveState --property=UnitFileState
		;;
	status)
		systemctl --user --no-pager status "$unit"
		;;
	journal)
		journal_since=${HAKUNEKO_JOURNAL_SINCE:-1 hour ago}
		journal_lines=${HAKUNEKO_JOURNAL_LINES:-100}
		journalctl --user --unit "$unit" --since "$journal_since" --no-pager --output short-iso-precise --lines "$journal_lines"
		;;
	*)
		printf 'Usage: %s {check|plan|stage|activate|install|verify|status|journal}\n' "$0" >&2
		exit 2
		;;
esac
