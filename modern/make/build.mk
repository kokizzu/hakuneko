.PHONY: build go-build frontend-build format-go clean-go-cache clean-go-cache-dir-plan clean-go-cache-dir-apply

build: frontend-build go-build

go-build:
	sh ./scripts/build-go.sh

frontend-build:
	sh ./scripts/build-frontend.sh

format-go:
	sh ./scripts/format-go.sh

clean-go-cache:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go clean -cache

clean-go-cache-dir-plan:
	sh ./scripts/clean-go-cache-dir.sh plan "$(GO_CACHE_DIR)"

clean-go-cache-dir-apply:
	sh ./scripts/clean-go-cache-dir.sh apply "$(GO_CACHE_DIR)"

.PHONY: report-connector-errors
report-connector-errors:
	node ./scripts/report-connector-errors.mjs
