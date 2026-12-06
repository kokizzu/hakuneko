.PHONY: web web-restart web-check inspect-library inspect-cbz

web: build
	sh ./scripts/run-web.sh

web-restart: build
	sh ./scripts/restart-web.sh

web-check: build
	HAKUNEKO_AUTO_SCAN=false HAKUNEKO_ADDR=127.0.0.1:41877 sh ./scripts/run-web.sh

inspect-library:
	sh ./scripts/inspect-library.sh

inspect-cbz:
	sh ./scripts/inspect-cbz.sh "$(ARCHIVE)" "$(ENTRY)" "$(PATTERN)"

.PHONY: refresh-nhentai-metadata refresh-nhentai-metadata-apply backfill-page-counts backfill-page-counts-apply
refresh-nhentai-metadata:
	go run ./cmd/refresh-nhentai-metadata

refresh-nhentai-metadata-apply:
	go run ./cmd/refresh-nhentai-metadata --apply

backfill-page-counts:
	go run ./cmd/backfill-page-counts

backfill-page-counts-apply:
	go run ./cmd/backfill-page-counts --apply

.PHONY: open-local-firefox
open-local-firefox:
	sh ./scripts/open-local-firefox.sh
