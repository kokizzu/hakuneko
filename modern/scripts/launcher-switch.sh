#!/bin/sh
set -eu

MODERN_DIR=/home/kyz/go/src/hakuneko/modern
APP="$MODERN_DIR/build/hakuneko-go"
WEB="$MODERN_DIR/svelte/dist"
LAUNCHER_SOURCE="$MODERN_DIR/scripts/desktop-launcher.sh"
LAUNCHER="$HOME/.local/bin/hakuneko-go"
SYSTEM_BIN=/usr/lib/hakuneko-desktop/hakuneko
BACKUP="$SYSTEM_BIN.codex-original-disabled"
TEMP="$SYSTEM_BIN.codex-new"
STATE="$HOME/.local/share/hakuneko-go/launcher.original-mode"

usage() {
	printf '%s\n' 'Usage: launcher-switch.sh check|plan|apply|rollback|verify' >&2
	exit 2
}

check() {
	sh -n "$0"
	sh -n "$LAUNCHER_SOURCE"
	[ -x "$APP" ] || { printf '%s\n' "Missing Go binary: $APP; run make build." >&2; exit 1; }
	[ -f "$WEB/index.html" ] || { printf '%s\n' "Missing frontend: $WEB/index.html; run make build." >&2; exit 1; }
	printf '%s\n' 'Launcher scripts parse cleanly; Go binary and Svelte output are present.'
}

plan() {
	[ -x "$APP" ] || { printf '%s\n' "Missing Go binary: $APP" >&2; exit 1; }
	[ -f "$WEB/index.html" ] || { printf '%s\n' "Missing frontend: $WEB/index.html" >&2; exit 1; }
	[ -f "$SYSTEM_BIN" ] || [ -L "$SYSTEM_BIN" ] || { printf '%s\n' "Missing system launcher target: $SYSTEM_BIN" >&2; exit 1; }
	printf '%s\n' 'Ready to replace the HakuNeko Desktop executable with the Go + Svelte launcher.'
	printf 'System entry: %s\n' /usr/bin/hakuneko-desktop
	printf 'Executable target: %s\n' "$SYSTEM_BIN"
	printf 'Installed Go launcher: %s\n' "$LAUNCHER"
	printf 'Launcher source: %s\n' "$LAUNCHER_SOURCE"
	printf 'Go binary: %s\n' "$APP"
	printf 'Frontend: %s\n' "$WEB"
	printf 'Original preserved at: %s (non-executable after apply)\n' "$BACKUP"
	printf 'Legacy bookmarks remain the import source: %s/.config/hakuneko-desktop/hakuneko.bookmarks\n' "$HOME"
	printf 'Go writes its separate SQLite database: %s/.local/share/hakuneko-go/library.sqlite\n' "$HOME"
	if [ -L "$SYSTEM_BIN" ]; then
		printf 'Current target is a symlink to: %s\n' "$(readlink "$SYSTEM_BIN")"
	else
		printf 'Current binary size: %s bytes\n' "$(stat -c %s "$SYSTEM_BIN")"
	fi
	if [ -e "$BACKUP" ]; then
		printf '%s\n' 'A rollback copy already exists; apply will verify it before proceeding.'
	fi
	printf '%s\n' 'Apply command: make -C /home/kyz/go/src/hakuneko/modern launcher-apply' 'Rollback command: make -C /home/kyz/go/src/hakuneko/modern launcher-rollback'
}

apply() {
	[ -x "$APP" ] || { printf '%s\n' "Missing Go binary: $APP; build first." >&2; exit 1; }
	[ -f "$WEB/index.html" ] || { printf '%s\n' "Missing frontend: $WEB/index.html; build first." >&2; exit 1; }
	if pgrep -af '[/]usr/lib/hakuneko-desktop/hakuneko' >/dev/null 2>&1; then
		printf '%s\n' 'Close the running original HakuNeko app before switching its launcher.' >&2
		exit 1
	fi
	mkdir -p "$(dirname "$LAUNCHER")"
	install -m 0755 "$LAUNCHER_SOURCE" "$LAUNCHER.tmp"
	mv -f "$LAUNCHER.tmp" "$LAUNCHER"
	if [ -L "$SYSTEM_BIN" ] && [ "$(readlink "$SYSTEM_BIN")" = "$LAUNCHER" ]; then
		[ -f "$BACKUP" ] || { printf '%s\n' 'Launcher is switched but the original binary backup is missing.' >&2; exit 1; }
		sudo chmod 0644 "$BACKUP"
		printf '%s\n' 'Go launcher is already active; original binary remains preserved and disabled.'
		exit 0
	fi
	if [ -L "$SYSTEM_BIN" ] || [ ! -f "$SYSTEM_BIN" ]; then
		printf '%s\n' "Refusing to replace an unexpected launcher state: $SYSTEM_BIN" >&2
		exit 1
	fi
	if [ -e "$BACKUP" ] && [ ! "$SYSTEM_BIN" -ef "$BACKUP" ]; then
		printf '%s\n' "Refusing to overwrite an unrelated backup: $BACKUP" >&2
		exit 1
	fi
	original_mode=$(stat -c %a "$SYSTEM_BIN")
	case "$original_mode" in
		*[!0-7]*|'') printf '%s\n' 'Could not read the original launcher mode.' >&2; exit 1 ;;
	esac
	mkdir -p "$(dirname "$STATE")"
	printf '%s\n' "$original_mode" > "$STATE.tmp"
	mv -f "$STATE.tmp" "$STATE"
	if [ ! -e "$BACKUP" ]; then
		sudo ln "$SYSTEM_BIN" "$BACKUP"
	fi
	if [ -e "$TEMP" ] || [ -L "$TEMP" ]; then
		sudo rm -f "$TEMP"
	fi
	sudo ln -s "$LAUNCHER" "$TEMP"
	sudo mv -Tf "$TEMP" "$SYSTEM_BIN"
	sudo chmod 0644 "$BACKUP"
	verify
	printf '%s\n' 'Go launcher installed. The original executable is preserved without execute permission.'
}

rollback() {
	[ -L "$SYSTEM_BIN" ] || { printf '%s\n' 'Rollback stopped: system launcher is not the expected Go symlink.' >&2; exit 1; }
	[ "$(readlink "$SYSTEM_BIN")" = "$LAUNCHER" ] || { printf '%s\n' 'Rollback stopped: system launcher points somewhere unexpected.' >&2; exit 1; }
	[ -f "$BACKUP" ] || { printf '%s\n' "Rollback copy is missing: $BACKUP" >&2; exit 1; }
	[ -f "$STATE" ] || { printf '%s\n' "Original mode record is missing: $STATE" >&2; exit 1; }
	read -r original_mode < "$STATE"
	case "$original_mode" in
		*[!0-7]*|'') printf '%s\n' 'Original launcher mode record is invalid.' >&2; exit 1 ;;
	esac
	sudo mv -Tf "$BACKUP" "$SYSTEM_BIN"
	sudo chmod "$original_mode" "$SYSTEM_BIN"
	rm -f "$STATE"
	printf '%s\n' 'Original HakuNeko launcher restored.'
}

verify() {
	[ -L "$SYSTEM_BIN" ] || { printf '%s\n' 'System launcher is not a symlink.' >&2; exit 1; }
	[ "$(readlink "$SYSTEM_BIN")" = "$LAUNCHER" ] || { printf '%s\n' 'System launcher does not point to the Go launcher.' >&2; exit 1; }
	[ -x "$LAUNCHER" ] || { printf '%s\n' 'Go desktop launcher is not executable.' >&2; exit 1; }
	[ -x "$APP" ] || { printf '%s\n' 'Go binary is not executable.' >&2; exit 1; }
	[ -f "$WEB/index.html" ] || { printf '%s\n' 'Svelte frontend is missing.' >&2; exit 1; }
	[ -f "$BACKUP" ] || { printf '%s\n' 'Original launcher backup is missing.' >&2; exit 1; }
	if [ -x "$BACKUP" ]; then
		printf '%s\n' 'Original launcher backup is still executable.' >&2
		exit 1
	fi
	printf '%s\n' 'Verified: HakuNeko Desktop resolves to the Go launcher; original binary is preserved but disabled.'
}

[ "$#" -eq 1 ] || usage
case "$1" in
	check) check ;;
	plan) plan ;;
	apply) apply ;;
	rollback) rollback ;;
	verify) verify ;;
	*) usage ;;
esac
