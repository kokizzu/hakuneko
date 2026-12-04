.PHONY: deps go-deps frontend-deps

deps: go-deps frontend-deps

go-deps:
	sh ./scripts/tidy-go-modules.sh

frontend-deps:
	sh ./scripts/install-frontend-deps.sh
