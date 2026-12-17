.PHONY: verify-live-reader-toolbar verify-running-pages verify-http-logs
verify-http-logs:
	sh ./scripts/verify-http-logs.sh

verify-running-pages:
	HAKUNEKO_READER_URL="$(HAKUNEKO_READER_URL)" node ./scripts/verify-running-pages.mjs

verify-live-reader-toolbar:
	node ./scripts/verify-live-reader-toolbar.mjs
