#!/usr/bin/env sh
set -eu
gofmt -w "$(dirname "$0")/../model/chapter_cache_test.go" "$(dirname "$0")/../model/settings_test.go" "$(dirname "$0")/../presentation/manga_cache_test.go" "$(dirname "$0")/../presentation/settings_test.go" "$(dirname "$0")/../presentation/disk_usage_test.go"
cd "$(dirname "$0")/.."

gofmt -w \
	cmd/hakuneko/main.go \
	cmd/backfill-reading-history/main.go \
	cmd/backfill-reading-history/main_test.go \
	conf/config.go \
	conf/config_test.go \
	domain/scanner.go \
	domain/scanner_test.go \
	domain/mangadex_rate_limit.go \
	domain/mangadex_rate_limit_test.go \
	domain/catalog.go \
	domain/catalog_test.go \
	domain/ocecomic.go \
	domain/ocecomic_test.go \
	domain/sources.go \
	domain/sources_test.go \
	domain/connector_health_test.go \
	model/store.go \
	model/store_test.go \
	model/reading_history_backfill.go \
	model/reading_history_backfill_test.go \
	model/bookmark_write.go \
	model/bookmark_write_test.go \
	model/source_catalog.go \
	model/source_catalog_test.go \
	model/queue_test.go \
	model/connector_health_test.go \
	presentation/routes.go \
	presentation/routes_test.go \
	presentation/catalog_routes.go \
	presentation/source_routes.go \
	presentation/source_routes_test.go \
	presentation/disk_usage.go \
	presentation/reader_test.go
