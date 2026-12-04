.PHONY: test verify-http verify-built-http verify-sources
test:
	sh ./scripts/test.sh

verify-http: verify-built-http

verify-built-http: build
	node ./scripts/smoke-built-http.mjs

.PHONY: verify-running-http
verify-running-http:
	node ./scripts/smoke-http.mjs

.PHONY: inspect-running-status
inspect-running-status:
	node ./scripts/inspect-running-status.mjs

.PHONY: worktree-status
worktree-status:
	sh ./scripts/worktree-status.sh

verify-sources:
	sh ./scripts/check-connectors.sh
