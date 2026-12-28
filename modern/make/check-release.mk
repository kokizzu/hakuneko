.PHONY: remote-status release-plan release-stage release-review release-review-build release-review-core release-review-storage release-review-ui release-review-connectors release-commit release-push verify-readme

remote-status:
	sh ./scripts/remote-status.sh

release-plan:
	sh ./scripts/release-modern.sh plan
release-stage:
	sh ./scripts/release-modern.sh stage
release-review:
	sh ./scripts/release-modern.sh review
release-review-build:
	sh ./scripts/release-modern.sh review-build
release-review-core:
	sh ./scripts/release-modern.sh review-core
release-review-storage:
	sh ./scripts/release-modern.sh review-storage
release-review-ui:
	sh ./scripts/release-modern.sh review-ui
release-review-connectors:
	sh ./scripts/release-modern.sh review-connectors
release-commit:
	sh ./scripts/release-modern.sh commit
release-push:
	sh ./scripts/release-modern.sh push

verify-readme:
	node ./scripts/verify-readme-assets.mjs
