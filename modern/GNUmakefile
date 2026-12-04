include Makefile

.PHONY: inspect-mangadex-source inspect-legacy-bookmarks inspect-user-bookmarks inspect-connector-checker verify-bookmark-sources
inspect-mangadex-source:
	sh ./scripts/inspect-mangadex-source.sh

inspect-legacy-bookmarks:
	sh ./scripts/inspect-mangadex-source.sh legacy

inspect-user-bookmarks:
	node ./scripts/inspect-user-bookmarks.mjs

inspect-connector-checker:
	sh ./scripts/inspect-mangadex-source.sh checker

verify-bookmark-sources:
	sh ./scripts/check-connectors.sh all-sampled
