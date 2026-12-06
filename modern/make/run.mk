.PHONY: web web-check inspect-library

web: build
	sh ./scripts/run-web.sh

web-check: build
	HAKUNEKO_AUTO_SCAN=false HAKUNEKO_ADDR=127.0.0.1:41877 sh ./scripts/run-web.sh

inspect-library:
	sh ./scripts/inspect-library.sh

.PHONY: refresh-nhentai-metadata refresh-nhentai-metadata-apply
refresh-nhentai-metadata:
	go run ./cmd/refresh-nhentai-metadata

refresh-nhentai-metadata-apply:
	go run ./cmd/refresh-nhentai-metadata --apply

.PHONY: open-local-firefox
open-local-firefox:
	sh ./scripts/open-local-firefox.sh
