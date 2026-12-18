.PHONY: build go-build frontend-build generate-favicon format-go clean-go-cache clean-go-cache-dir-plan clean-go-cache-dir-apply clean-task-scratch-plan clean-task-scratch-apply clean-task-files-plan clean-task-files-apply archive-task-files-plan archive-task-files-apply archive-task-files-verify test-clean-task-scratch test-clean-go-cache-dir

build: frontend-build go-build

go-build:
	sh ./scripts/build-go.sh

frontend-build:
	sh ./scripts/build-frontend.sh

generate-favicon:
	sh ./scripts/generate-favicon.sh

format-go:
	sh ./scripts/format-go.sh

clean-go-cache:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go clean -cache

clean-go-cache-dir-plan:
	sh ./scripts/clean-go-cache-dir.sh plan "$(GO_CACHE_DIR)"

clean-go-cache-dir-apply:
	sh ./scripts/clean-go-cache-dir.sh apply "$(GO_CACHE_DIR)"

TASK_SCRATCH_DIR ?=
TASK_SCRATCH_PLAN ?=
clean-task-scratch-plan:
	node ./scripts/clean-task-scratch.mjs plan "$(TASK_SCRATCH_DIR)" "$(TASK_SCRATCH_PLAN)"

clean-task-scratch-apply:
	node ./scripts/clean-task-scratch.mjs apply "$(TASK_SCRATCH_DIR)" "$(TASK_SCRATCH_PLAN)"

TASK_SCRATCH_FILES ?=
clean-task-files-plan:
	node ./scripts/clean-task-scratch.mjs files-plan "$(TASK_SCRATCH_FILES)" "$(TASK_SCRATCH_PLAN)"

clean-task-files-apply:
	node ./scripts/clean-task-scratch.mjs files-apply "$(TASK_SCRATCH_PLAN)"

TASK_SCRATCH_ARCHIVE_DIR ?=
TASK_SCRATCH_ARCHIVE_PLAN ?=
archive-task-files-plan:
	node ./scripts/clean-task-scratch.mjs files-archive-plan "$(TASK_SCRATCH_FILES)" "$(TASK_SCRATCH_ARCHIVE_DIR)" "$(TASK_SCRATCH_ARCHIVE_PLAN)"

archive-task-files-apply:
	node ./scripts/clean-task-scratch.mjs files-archive-apply "$(TASK_SCRATCH_ARCHIVE_PLAN)"

archive-task-files-verify:
	node ./scripts/clean-task-scratch.mjs files-archive-verify "$(TASK_SCRATCH_ARCHIVE_PLAN)"

test-clean-task-scratch:
	node --test ./scripts/clean-task-scratch.test.mjs

test-clean-go-cache-dir:
	node --test ./scripts/clean-go-cache-dir.test.mjs

.PHONY: report-connector-errors
report-connector-errors:
	node ./scripts/report-connector-errors.mjs
