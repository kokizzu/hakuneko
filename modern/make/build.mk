.PHONY: build go-build frontend-build format-go clean-go-cache

build: frontend-build go-build

go-build:
	sh ./scripts/build-go.sh

frontend-build:
	sh ./scripts/build-frontend.sh

format-go:
	sh ./scripts/format-go.sh

clean-go-cache:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go clean -cache

.PHONY: report-connector-errors
report-connector-errors:
	node ./scripts/report-connector-errors.mjs
