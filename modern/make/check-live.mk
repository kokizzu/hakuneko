.PHONY: verify-http verify-built-http verify-running-http verify-running-reader inspect-running-status
HAKUNEKO_READER_PAGE_INDEX ?= 0
HAKUNEKO_READER_COMPARE_LOCAL ?= 0

verify-http: verify-built-http

verify-built-http: build
	node ./scripts/smoke-built-http.mjs

verify-running-http:
	node ./scripts/smoke-http.mjs

verify-running-reader:
	HAKUNEKO_READER_PAGE_INDEX="$(HAKUNEKO_READER_PAGE_INDEX)" \
	HAKUNEKO_READER_COMPARE_LOCAL="$(HAKUNEKO_READER_COMPARE_LOCAL)" \
	node ./scripts/verify-reader-cases.mjs

inspect-running-status:
	node ./scripts/inspect-running-status.mjs
