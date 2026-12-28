.PHONY: retry-failed-plan retry-failed-apply retry-failed-clean-plan test-retry-failed queue-skip-plan queue-skip-apply test-queue-skip canonical-source-link-plan canonical-source-link-apply test-canonical-source-link faulty-connectors-plan faulty-connectors-apply

RETRY_CONNECTOR ?=
RETRY_ERROR_PREFIX ?= no page images found
RETRY_ERROR_CONTAINS ?=
RETRY_PLAN ?=
RETRY_ARCHIVE ?=
retry-failed-plan:
	node ./scripts/retry-verified-failures.mjs plan "$(RETRY_CONNECTOR)" "$(RETRY_ERROR_PREFIX)" "$(RETRY_ERROR_CONTAINS)" "$(RETRY_PLAN)"

retry-failed-apply:
	node ./scripts/retry-verified-failures.mjs apply "$(RETRY_PLAN)"

retry-failed-clean-plan:
	node ./scripts/retry-verified-failures.mjs archive-clean "$(RETRY_PLAN)" "$(RETRY_ARCHIVE)"

test-retry-failed:
	node --test ./scripts/retry-verified-failures.test.mjs

QUEUE_SKIP_INPUT ?=
QUEUE_SKIP_PLAN ?=
queue-skip-plan:
	node ./scripts/skip-verified-queue.mjs plan "$(QUEUE_SKIP_INPUT)" "$(QUEUE_SKIP_PLAN)"

queue-skip-apply:
	node ./scripts/skip-verified-queue.mjs apply "$(QUEUE_SKIP_PLAN)"

test-queue-skip:
	node --test ./scripts/skip-verified-queue.test.mjs

CANONICAL_SOURCE_LINK_INPUT ?=
CANONICAL_SOURCE_LINK_PLAN ?=
canonical-source-link-plan:
	node ./scripts/link-canonical-source.mjs plan "$(CANONICAL_SOURCE_LINK_INPUT)" "$(CANONICAL_SOURCE_LINK_PLAN)"

canonical-source-link-apply:
	node ./scripts/link-canonical-source.mjs apply "$(CANONICAL_SOURCE_LINK_PLAN)"

test-canonical-source-link:
	node --test ./scripts/link-canonical-source.test.mjs

FAULTY_CONNECTOR_PLAN ?= /tmp/hakuneko-faulty-connectors-plan.json
faulty-connectors-plan:
	node ./scripts/faulty-connectors.mjs plan "$(FAULTY_CONNECTOR_PLAN)"

faulty-connectors-apply:
	node ./scripts/faulty-connectors.mjs apply "$(FAULTY_CONNECTOR_PLAN)"
