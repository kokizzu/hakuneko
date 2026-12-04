.PHONY: test verify-http

test:
	sh ./scripts/test.sh

verify-http:
	node ./scripts/smoke-http.mjs
