.DEFAULT_GOAL := help

include make/build.mk
include make/deps.mk
include make/run.mk
include make/check.mk
include make/launcher.mk
include make/publish.mk
include make/publish-isolated.mk

.PHONY: help
help:
	@printf '%s\n' 'HakuNeko Go + Svelte MPA' '  make build              build frontend and backend' '  make web                run the local application' '  make web-check          run locally without starting an automatic scan' '  make test               run focused Go tests' '  make verify-http        smoke test the local MPA and API' '  make verify-sources     check bookmark source chapter/image parsing' '  make launcher-check     check launcher scripts and build assets' '  make launcher-plan      preview the reversible desktop launcher switch' '  make launcher-apply     replace the system HakuNeko launcher with Go' '  make launcher-rollback  restore the original desktop launcher' '  make publish-stage      stage only the modern Go + Svelte app' '  make publish-review     review staged paths and whitespace' '  make publish-commit     commit only the staged modern app'
	@printf '%s\n' '  make publish-stage-isolated  stage the modern app without unrelated index changes' '  make publish-review-isolated review the isolated staged paths' '  make publish-commit-isolated commit only the isolated modern app paths'
