#!/usr/bin/env sh
set -eu
gofmt -w "$(dirname "$0")/../model/chapter_cache_test.go" "$(dirname "$0")/../model/settings_test.go" "$(dirname "$0")/../presentation/manga_cache_test.go" "$(dirname "$0")/../presentation/settings_test.go"
cd "$(dirname "$0")/.."

gofmt -w \
	cmd/hakuneko/main.go \
	conf/config.go \
	conf/config_test.go \
	domain/scanner.go \
	domain/connector_health_test.go \
	model/store.go \
	model/queue_test.go \
	model/connector_health_test.go \
	presentation/routes.go \
	presentation/disk_usage.go \
	presentation/reader_test.go
