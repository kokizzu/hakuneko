#!/bin/sh
set -eu

rg -n -C 20 \
	'func \(mangaDexConnector\) ListChapters|func \(mangaDexConnector\) ListPages|func fetchJSON|func fetchBytes' \
	domain/connectors.go

printf '\n--- connector registry ---\n'
rg -n -A 90 '^func NewConnectors' domain/connectors.go

printf '\n--- live source-check selection ---\n'
rg -n -C 2 'bookmark|Connector|connector|mangadex|mangahere|hentai2read' \
	cmd/check-connectors scripts/check-connectors.sh || true

printf '\n--- make targets ---\n'
rg -n '^[A-Za-z0-9_.%-]+:' Makefile make

printf '\n--- publishing rules ---\n'
rg -n '^' scripts/publish-modern.sh
