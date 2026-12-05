#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."

gofmt -w \
	cmd/hakuneko/main.go \
	conf/config.go \
	conf/config_test.go \
	domain/scanner.go \
	domain/connector_health_test.go \
	model/store.go \
	model/connector_health_test.go \
	presentation/routes.go \
	presentation/reader_test.go
