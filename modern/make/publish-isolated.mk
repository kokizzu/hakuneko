.PHONY: publish-stage-isolated
publish-stage-isolated:
	sh ./scripts/publish-modern-isolated.sh stage

.PHONY: publish-review-isolated
publish-review-isolated:
	sh ./scripts/publish-modern-isolated.sh review

.PHONY: publish-commit-isolated
publish-commit-isolated:
	sh ./scripts/publish-modern-isolated.sh commit
