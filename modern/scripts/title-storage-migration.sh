#!/usr/bin/env sh
set -eu

mode=${1:-}
database=${2:-}
download_root=${3:-}
manifest=${4:-}
backup=${5:-}
app_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$app_dir"
export GOCACHE="${GOCACHE:-/tmp/hakuneko-modern-go-cache}"

unit=hakuneko-go.service
address=127.0.0.1:4077
service_stopped=0
readiness_attempt_limit=90

if [ "$mode" != apply ] && [ "$mode" != rollback ]; then
	printf 'Unsupported title-storage migration mode: %s\n' "$mode" >&2
	exit 2
fi
if [ -z "$database" ] || [ -z "$download_root" ] || [ -z "$manifest" ] || [ -z "$backup" ]; then
	printf '%s\n' 'Database, download root, manifest, and backup paths are required.' >&2
	exit 2
fi
if ! systemctl --user is-active --quiet "$unit"; then
	printf 'Refusing migration: %s is not active.\n' "$unit" >&2
	exit 1
fi

verify_live_paths() {
	response=$(curl -fsS "http://$address/api/status") || return 1
	reported_database=$(printf '%s' "$response" | jq -er '.database') || return 1
	reported_root=$(printf '%s' "$response" | jq -er '.downloadDirectory') || return 1
	if [ "$reported_database" != "$database" ]; then
		printf 'Refusing migration: live database is %s, requested %s.\n' "$reported_database" "$database" >&2
		return 1
	fi
	if [ "$reported_root" != "$download_root" ]; then
		printf 'Refusing migration: live download root is %s, requested %s.\n' "$reported_root" "$download_root" >&2
		return 1
	fi
}

verify_service_ready() {
	attempt=0
	while [ "$attempt" -lt "$readiness_attempt_limit" ]; do
		if systemctl --user is-active --quiet "$unit"; then
			if verify_live_paths; then
				return 0
			fi
		fi
		attempt=$((attempt + 1))
		sleep 1
	done
	printf 'The restarted %s did not become ready with the expected database and download root.\n' "$unit" >&2
	systemctl --user --no-pager status "$unit" >&2 || true
	return 1
}

finish() {
	result=$?
	trap - EXIT INT TERM
	if [ "$service_stopped" -eq 1 ]; then
		if systemctl --user start "$unit"; then
			if ! verify_service_ready; then
				[ "$result" -ne 0 ] || result=1
			fi
		else
			printf 'Failed to restart %s after the migration command.\n' "$unit" >&2
			[ "$result" -ne 0 ] || result=1
		fi
	fi
	exit "$result"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

verify_live_paths || exit 1
report=$(go run ./cmd/migrate-title-storage --mode report --database "$database" --download-root "$download_root" --manifest "$manifest")
manifest_state=$(printf '%s' "$report" | jq -er '.plan.state')
if [ "$mode" = apply ]; then
	if [ "$manifest_state" != planned ]; then
		printf 'Refusing apply: migration plan state is %s, expected planned.\n' "$manifest_state" >&2
		exit 1
	fi
	blocked=$(printf '%s' "$report" | jq -er '([.plan.byConnector[].blocked] | add) // 0')
	if [ "$blocked" -ne 0 ]; then
		printf 'Refusing apply: the reviewed plan still has %s blocked paths. Inspect title-storage-report and resolve them first.\n' "$blocked" >&2
		exit 1
	fi
else
	if [ "$manifest_state" != verified ]; then
		printf 'Refusing rollback: migration state is %s, expected verified.\n' "$manifest_state" >&2
		exit 1
	fi
fi

backup_directory=$(dirname -- "$backup")
if [ ! -d "$backup_directory" ]; then
	printf 'Backup directory must already exist on the reviewed backup volume: %s\n' "$backup_directory" >&2
	exit 1
fi
if [ -e "$backup" ]; then
	printf 'Refusing to overwrite existing database backup: %s\n' "$backup" >&2
	exit 1
fi
go run ./cmd/manga-ratings --backup "$backup" --check-backup-path

service_stopped=1
systemctl --user stop "$unit"
if systemctl --user is-active --quiet "$unit"; then
	printf '%s remained active after stop was requested.\n' "$unit" >&2
	exit 1
fi

backup_result=$(go run ./cmd/manga-ratings --database "$database" --backup "$backup" --backup-only)
backup_bytes=$(printf '%s' "$backup_result" | jq -er '.bytes')
if [ "$backup_bytes" -lt 1 ]; then
	printf 'Verified backup has invalid size: %s bytes.\n' "$backup_bytes" >&2
	exit 1
fi
printf 'Verified SQLite backup: %s (%s bytes)\n' "$backup" "$backup_bytes"

go run ./cmd/migrate-title-storage --mode "$mode" --database "$database" --download-root "$download_root" --manifest "$manifest"
if [ "$mode" = apply ]; then
	go run ./cmd/migrate-title-storage --mode verify --database "$database" --download-root "$download_root" --manifest "$manifest"
else
	go run ./cmd/migrate-title-storage --mode verify-rollback --database "$database" --download-root "$download_root" --manifest "$manifest"
fi
