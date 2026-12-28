.PHONY: verify-http verify-built-http verify-running-http verify-running-reader inspect-running-status

verify-http: verify-built-http

verify-built-http: build
	node ./scripts/smoke-built-http.mjs

verify-running-http:
	node ./scripts/smoke-http.mjs

verify-running-reader:
	node ./scripts/verify-reader-cases.mjs

inspect-running-status:
	node ./scripts/inspect-running-status.mjs
