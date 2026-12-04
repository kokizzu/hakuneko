.PHONY: launcher-check launcher-plan launcher-apply launcher-rollback launcher-verify

launcher-check:
	sh ./scripts/launcher-switch.sh check

launcher-plan:
	sh ./scripts/launcher-switch.sh plan

launcher-apply: build
	sh ./scripts/launcher-switch.sh apply

launcher-rollback:
	sh ./scripts/launcher-switch.sh rollback

launcher-verify:
	sh ./scripts/launcher-switch.sh verify
