.PHONY: verify-live-reader-toolbar verify-running-pages
verify-running-pages:
	HAKUNEKO_READER_URL="$(HAKUNEKO_READER_URL)" node ./scripts/verify-running-pages.mjs

verify-live-reader-toolbar:
	node ./scripts/verify-live-reader-toolbar.mjs
