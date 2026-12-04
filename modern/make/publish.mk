.PHONY: publish-stage publish-review publish-commit

publish-stage:
	sh ./scripts/publish-modern.sh stage

publish-review:
	sh ./scripts/publish-modern.sh review

publish-commit:
	sh ./scripts/publish-modern.sh commit
