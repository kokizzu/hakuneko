.PHONY: detach-bookmarks-plan detach-bookmarks-apply plan-bookmark-links bookmark-tags-plan bookmark-tags-apply bookmark-tags-verify bookmark-title-correction-plan bookmark-title-correction-apply mangakatana-tags-plan mangakatana-tags-apply mangakatana-tags-verify

BOOKMARK_DETACH_INPUT ?=
BOOKMARK_DETACH_PLAN ?=
detach-bookmarks-plan:
	node ./scripts/detach-bookmarks.mjs plan "$(BOOKMARK_DETACH_INPUT)" "$(BOOKMARK_DETACH_PLAN)"

detach-bookmarks-apply:
	node ./scripts/detach-bookmarks.mjs apply "$(BOOKMARK_DETACH_PLAN)"

LINK_FILE ?=
LINK_PLAN ?=
plan-bookmark-links:
	go run ./cmd/import-bookmarks -file "$(LINK_FILE)" -plan "$(LINK_PLAN)"

BOOKMARK_TAG_CONNECTOR ?= mangaread
BOOKMARK_TAG_MANGA_ID ?=
BOOKMARK_TAG_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
BOOKMARK_TAG_PLAN ?= $(HOME)/.local/state/codex/hakuneko/$(BOOKMARK_TAG_CONNECTOR)-bookmark-tags-plan.json
BOOKMARK_TAG_REPORT ?= $(HOME)/.local/state/codex/hakuneko/$(BOOKMARK_TAG_CONNECTOR)-bookmark-tags-report.json
BOOKMARK_TAG_DELAY_MS ?= 900
bookmark-tags-plan:
	test -n "$(BOOKMARK_TAG_CONNECTOR)"
	go run ./cmd/refresh-bookmark-tags --mode plan --connector "$(BOOKMARK_TAG_CONNECTOR)" --manga-id "$(BOOKMARK_TAG_MANGA_ID)" --database "$(BOOKMARK_TAG_DATABASE)" --plan "$(BOOKMARK_TAG_PLAN)"

bookmark-tags-apply:
	test -s "$(BOOKMARK_TAG_PLAN)"
	go run ./cmd/refresh-bookmark-tags --mode apply --connector "$(BOOKMARK_TAG_CONNECTOR)" --database "$(BOOKMARK_TAG_DATABASE)" --plan "$(BOOKMARK_TAG_PLAN)" --report "$(BOOKMARK_TAG_REPORT)" --delay-ms "$(BOOKMARK_TAG_DELAY_MS)"

bookmark-tags-verify:
	test -s "$(BOOKMARK_TAG_PLAN)"
	test -s "$(BOOKMARK_TAG_REPORT)"
	go run ./cmd/refresh-bookmark-tags --mode verify --connector "$(BOOKMARK_TAG_CONNECTOR)" --database "$(BOOKMARK_TAG_DATABASE)" --plan "$(BOOKMARK_TAG_PLAN)" --report "$(BOOKMARK_TAG_REPORT)"

BOOKMARK_TITLE_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
BOOKMARK_TITLE_CONNECTOR ?=
BOOKMARK_TITLE_MANGA_ID ?=
BOOKMARK_TITLE_EXPECTED ?=
BOOKMARK_TITLE_NEW ?=
bookmark-title-correction-plan:
	test -n "$(BOOKMARK_TITLE_CONNECTOR)" -a -n "$(BOOKMARK_TITLE_MANGA_ID)" -a -n "$(BOOKMARK_TITLE_EXPECTED)" -a -n "$(BOOKMARK_TITLE_NEW)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/update-bookmark-title --database "$(BOOKMARK_TITLE_DATABASE)" --connector "$(BOOKMARK_TITLE_CONNECTOR)" --manga-id "$(BOOKMARK_TITLE_MANGA_ID)" --expected-title "$(BOOKMARK_TITLE_EXPECTED)" --title "$(BOOKMARK_TITLE_NEW)"

bookmark-title-correction-apply:
	test -n "$(BOOKMARK_TITLE_CONNECTOR)" -a -n "$(BOOKMARK_TITLE_MANGA_ID)" -a -n "$(BOOKMARK_TITLE_EXPECTED)" -a -n "$(BOOKMARK_TITLE_NEW)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/update-bookmark-title --database "$(BOOKMARK_TITLE_DATABASE)" --connector "$(BOOKMARK_TITLE_CONNECTOR)" --manga-id "$(BOOKMARK_TITLE_MANGA_ID)" --expected-title "$(BOOKMARK_TITLE_EXPECTED)" --title "$(BOOKMARK_TITLE_NEW)" --apply

MANGAKATANA_TAG_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
MANGAKATANA_TAG_PLAN ?= $(HOME)/.local/state/codex/hakuneko/mangakatana-tags-plan-20261214.json
MANGAKATANA_TAG_REPORT ?= $(HOME)/.local/state/codex/hakuneko/mangakatana-tags-report-20261214.json
MANGAKATANA_TAG_DELAY_MS ?= 900
mangakatana-tags-plan:
	go run ./cmd/refresh-bookmark-tags --mode plan --connector mangakatana --database "$(MANGAKATANA_TAG_DATABASE)" --plan "$(MANGAKATANA_TAG_PLAN)"

mangakatana-tags-apply:
	test -s "$(MANGAKATANA_TAG_PLAN)"
	go run ./cmd/refresh-bookmark-tags --mode apply --connector mangakatana --database "$(MANGAKATANA_TAG_DATABASE)" --plan "$(MANGAKATANA_TAG_PLAN)" --report "$(MANGAKATANA_TAG_REPORT)" --delay-ms "$(MANGAKATANA_TAG_DELAY_MS)"

mangakatana-tags-verify:
	test -s "$(MANGAKATANA_TAG_PLAN)"
	test -s "$(MANGAKATANA_TAG_REPORT)"
	go run ./cmd/refresh-bookmark-tags --mode verify --connector mangakatana --database "$(MANGAKATANA_TAG_DATABASE)" --plan "$(MANGAKATANA_TAG_PLAN)" --report "$(MANGAKATANA_TAG_REPORT)"
