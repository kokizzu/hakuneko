#!/usr/bin/env sh
set -eu

mode=${1:-plan}
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$root"

approved_files='
modern/README.md
README.asciidoc
modern/cmd/hakuneko/main.go
modern/cmd/hakuneko/main_test.go
modern/cmd/import-bookmarks/main.go
modern/cmd/inspect-library/main.go
modern/cmd/reset-connector-rate-limit/main.go
modern/domain/asura.go
modern/domain/asura_test.go
modern/domain/catalog.go
modern/domain/catalog_test.go
modern/domain/connector_health_test.go
modern/domain/connectors.go
modern/domain/connectors_http_test.go
modern/domain/manga_here.go
modern/domain/nhentai.go
modern/domain/nhentai_test.go
modern/domain/ocecomic.go
modern/domain/ocecomic_test.go
modern/domain/mangadex_test.go
modern/domain/mangahere_test.go
modern/domain/scanner.go
modern/domain/scanner_test.go
modern/domain/sources.go
modern/domain/sources_test.go
modern/docs/screenshots/manga.png
modern/docs/screenshots/overview.png
modern/docs/upstream-feature-parity.md
modern/make/build.mk
modern/make/check.mk
modern/model/bookmark.go
modern/model/bookmark_write.go
modern/model/bookmark_write_test.go
modern/model/chapter_cache_test.go
modern/model/connector_health_test.go
modern/model/database_usage_test.go
modern/model/queue_test.go
modern/model/settings_test.go
modern/model/store.go
modern/model/source_catalog.go
modern/model/source_catalog_test.go
modern/presentation/disk_usage.go
modern/presentation/disk_usage_test.go
modern/presentation/catalog_routes.go
modern/presentation/manga_cache_test.go
modern/presentation/routes.go
modern/presentation/routes_test.go
modern/presentation/source_routes.go
modern/presentation/source_routes_test.go
modern/presentation/settings_test.go
modern/scripts/format-go.sh
modern/scripts/import-bookmarks.sh
modern/scripts/remote-status.sh
modern/scripts/release-sync-plan.mjs
modern/scripts/inspect-running-status.mjs
modern/scripts/report-connector-errors.mjs
modern/scripts/release-modern.sh
modern/scripts/smoke-built-http.mjs
modern/scripts/smoke-http.mjs
modern/scripts/verify-readme-assets.mjs
modern/scripts/verify-browser.mjs
modern/svelte/src/app.css
modern/svelte/src/lib/reader-state.js
modern/svelte/src/views/Bookmarks.svelte
modern/svelte/src/views/Dashboard.svelte
modern/svelte/src/views/Manga.svelte
modern/svelte/src/views/Reader.svelte
modern/svelte/src/views/Settings.svelte
'

verify_primary() {
	branch=$(git branch --show-current)
	if [ "$branch" != master ]; then
		printf 'Expected the verified primary branch master, found %s\n' "$branch" >&2
		exit 1
	fi
	url=$(git remote get-url fork)
	case "$url" in
		ssh://git@github.com/kokizzu/hakuneko.git|git@github.com:kokizzu/hakuneko.git|https://github.com/kokizzu/hakuneko.git) ;;
		*) printf 'Remote fork does not identify kokizzu/Hakuneko: %s\n' "$url" >&2; exit 1 ;;
	esac
	default_ref=$(git ls-remote --symref fork HEAD | awk '$1 == "ref:" { print $2; exit }')
	if [ "$default_ref" != refs/heads/master ]; then
		printf 'kokizzu/Hakuneko advertises %s as its default branch\n' "${default_ref:-unknown}" >&2
		exit 1
	fi
}

verify_staged_paths() {
	for file in $(git diff --cached --name-only); do
		case "$approved_files" in
			*"
$file
"*) ;;
			*) printf 'Refusing to publish an unapproved staged path: %s\n' "$file" >&2; exit 1 ;;
		esac
	done
}

case "$mode" in
	plan)
		verify_primary
		printf '%s\n' 'Verified target: fork (kokizzu/Hakuneko), refs/heads/master'
		printf '%s\n' 'Exact candidate paths:'
		printf '%s' "$approved_files" | awk 'NF { print }'
		printf '%s\n' 'Current status for candidate paths:'
		git status --short --untracked-files=all -- modern
		printf '%s\n' 'Tracked change summary:'
		git diff --stat -- modern
		;;
	stage)
		verify_primary
		if ! git diff --cached --quiet; then
			verify_staged_paths
		fi
		git add -- \
			modern/README.md \
			README.asciidoc \
			modern/cmd/hakuneko/main.go \
			modern/cmd/hakuneko/main_test.go \
			modern/cmd/import-bookmarks/main.go \
			modern/cmd/inspect-library/main.go \
			modern/cmd/reset-connector-rate-limit/main.go \
			modern/domain/asura.go \
			modern/domain/asura_test.go \
	modern/domain/catalog.go \
	modern/domain/catalog_test.go \
			modern/domain/connector_health_test.go \
			modern/domain/connectors.go \
			modern/domain/connectors_http_test.go \
			modern/domain/manga_here.go \
			modern/domain/nhentai.go \
			modern/domain/nhentai_test.go \
			modern/domain/mangadex_test.go \
			modern/domain/mangahere_test.go \
			modern/domain/scanner.go \
			modern/domain/scanner_test.go \
	modern/domain/sources.go \
	modern/domain/sources_test.go \
			modern/docs/screenshots/manga.png \
			modern/docs/screenshots/overview.png \
			modern/docs/upstream-feature-parity.md \
			modern/make/build.mk \
			modern/make/check.mk \
			modern/model/bookmark.go \
	modern/model/bookmark_write.go \
	modern/model/bookmark_write_test.go \
			modern/model/chapter_cache_test.go \
			modern/model/connector_health_test.go \
			modern/model/database_usage_test.go \
			modern/model/queue_test.go \
			modern/model/settings_test.go \
			modern/model/store.go \
	modern/model/source_catalog.go \
	modern/model/source_catalog_test.go \
			modern/presentation/disk_usage.go \
			modern/presentation/disk_usage_test.go \
	modern/presentation/catalog_routes.go \
			modern/presentation/manga_cache_test.go \
			modern/presentation/routes.go \
			modern/presentation/routes_test.go \
	modern/presentation/source_routes.go \
	modern/presentation/source_routes_test.go \
			modern/presentation/settings_test.go \
			modern/scripts/format-go.sh \
			modern/scripts/import-bookmarks.sh \
			modern/scripts/remote-status.sh \
			modern/scripts/release-sync-plan.mjs \
			modern/scripts/inspect-running-status.mjs \
			modern/scripts/report-connector-errors.mjs \
			modern/scripts/release-modern.sh \
			modern/scripts/smoke-built-http.mjs \
			modern/scripts/smoke-http.mjs \
			modern/scripts/verify-readme-assets.mjs \
			modern/scripts/verify-browser.mjs \
			modern/svelte/src/app.css \
			modern/svelte/src/lib/reader-state.js \
			modern/svelte/src/views/Bookmarks.svelte \
			modern/svelte/src/views/Dashboard.svelte \
			modern/svelte/src/views/Manga.svelte \
			modern/svelte/src/views/Reader.svelte \
			modern/svelte/src/views/Settings.svelte
		verify_staged_paths
		git diff --cached --stat
		;;
	review)
		verify_staged_paths
		check_status=0
		git diff --cached --check || check_status=$?
		git diff --cached --stat
		git diff --cached --color=never
		exit "$check_status"
	;;
	review-build)
		git diff --cached --color=never -- modern/make/build.mk modern/make/check.mk
		;;
	review-core)
		git diff --cached --color=never -- README.asciidoc modern/README.md modern/docs/upstream-feature-parity.md modern/cmd/hakuneko/main.go modern/cmd/inspect-library/main.go modern/domain/scanner.go modern/domain/scanner_test.go modern/domain/connector_health_test.go modern/scripts/inspect-running-status.mjs
		;;
	review-storage)
		git diff --cached --color=never -- modern/model/bookmark.go modern/model/bookmark_write.go modern/model/bookmark_write_test.go modern/model/connector_health_test.go modern/model/store.go modern/model/source_catalog.go modern/model/source_catalog_test.go modern/model/database_usage_test.go modern/model/queue_test.go modern/presentation/catalog_routes.go modern/presentation/disk_usage.go modern/presentation/disk_usage_test.go modern/presentation/routes.go modern/presentation/routes_test.go modern/presentation/source_routes.go modern/presentation/source_routes_test.go modern/presentation/manga_cache_test.go modern/presentation/settings_test.go
		;;
	review-ui)
		git diff --cached --color=never -- modern/svelte/src/app.css modern/svelte/src/views/Bookmarks.svelte modern/svelte/src/views/Dashboard.svelte modern/svelte/src/views/Manga.svelte modern/svelte/src/views/Reader.svelte modern/svelte/src/views/Settings.svelte modern/scripts/verify-browser.mjs modern/scripts/verify-readme-assets.mjs modern/scripts/smoke-built-http.mjs modern/docs/screenshots/overview.png modern/docs/screenshots/manga.png
		;;
	review-connectors)
		git diff --cached --color=never -- modern/domain/catalog.go modern/domain/catalog_test.go modern/domain/sources.go modern/domain/sources_test.go modern/domain/connectors.go modern/domain/connectors_http_test.go modern/domain/asura.go modern/domain/asura_test.go modern/domain/manga_here.go modern/domain/nhentai.go modern/domain/nhentai_test.go modern/domain/mangadex_test.go modern/domain/mangahere_test.go modern/model/chapter_cache_test.go modern/model/settings_test.go modern/cmd/import-bookmarks/main.go modern/scripts/format-go.sh modern/scripts/import-bookmarks.sh modern/scripts/report-connector-errors.mjs
		;;
	commit)
		verify_primary
		verify_staged_paths
		git diff --cached --check
		git commit -m 'Complete HakuNeko Go manga queue and refresh UI'
		;;
	push)
		verify_primary
		git push fork master
		;;
	*) printf 'Unknown release mode: %s\n' "$mode" >&2; exit 2 ;;
esac
