.PHONY: test verify-http verify-sources

test:
	sh ./scripts/test.sh

verify-http:
	node ./scripts/smoke-http.mjs

verify-sources:
	sh ./scripts/check-connectors.sh
