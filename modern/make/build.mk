.PHONY: build go-build frontend-build format-go

build: frontend-build go-build

go-build:
	sh ./scripts/build-go.sh

frontend-build:
	sh ./scripts/build-frontend.sh

format-go:
	sh ./scripts/format-go.sh
