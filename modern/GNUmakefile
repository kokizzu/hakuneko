include Makefile

.PHONY: inspect-mangadex-source inspect-legacy-bookmarks inspect-user-bookmarks inspect-connector-checker inspect-user-upstream inspect-auto-download review-original-upstream publish-user-fork-plan publish-user-fork-apply verify-bookmark-sources verify-browser
inspect-mangadex-source:
	sh ./scripts/inspect-mangadex-source.sh

inspect-legacy-bookmarks:
	sh ./scripts/inspect-mangadex-source.sh legacy

inspect-user-bookmarks:
	node ./scripts/inspect-user-bookmarks.mjs

inspect-connector-checker:
	sh ./scripts/inspect-mangadex-source.sh checker

inspect-user-upstream:
	sh ./scripts/inspect-user-upstream.sh

inspect-auto-download:
	sh ./scripts/inspect-auto-download.sh

verify-browser:
	sh ./scripts/build-frontend.sh
	sh ./scripts/build-go.sh
	HAKUNEKO_VERIFY_BROWSER_SCREENSHOTS="$${HAKUNEKO_VERIFY_BROWSER_SCREENSHOTS:-0}" node ./scripts/verify-browser.mjs

review-original-upstream:
	sh ./scripts/review-original-upstream.sh

publish-user-fork-plan:
	sh ./scripts/publish-to-user-fork.sh plan

publish-user-fork-apply:
	sh ./scripts/publish-to-user-fork.sh apply

verify-bookmark-sources:
	sh ./scripts/check-connectors.sh all-sampled
