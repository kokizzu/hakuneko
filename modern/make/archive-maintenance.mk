.PHONY: normalize-archive-extensions-plan normalize-archive-extensions-verify normalize-archive-extensions-report normalize-archive-extensions-apply normalize-archive-extensions-rollback inspect-library inspect-cbz extract-cbz-entry audit-cbz-image-types test-audit-cbz-image-types preview-archive-triage-batch record-archive-triage-batch test-record-archive-triage-batch check-cbz-integrity test-check-cbz-integrity audit-archive-error-register test-archive-error-register repair-cbz-plan repair-cbz-apply refresh-nhentai-metadata refresh-nhentai-metadata-apply backfill-page-counts backfill-page-counts-apply open-local-firefox

ARCHIVE_EXTENSION_ROOT ?= /media/kyz/sshflashtor/Manga
ARCHIVE_EXTENSION_PLAN ?= $(HOME)/.local/state/codex/hakuneko-title-storage/archive-extension-normalization-20261222.json
normalize-archive-extensions-plan:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/normalize-archive-extensions --mode plan --root "$(ARCHIVE_EXTENSION_ROOT)" --plan "$(ARCHIVE_EXTENSION_PLAN)"

normalize-archive-extensions-verify:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/normalize-archive-extensions --mode verify --root "$(ARCHIVE_EXTENSION_ROOT)" --plan "$(ARCHIVE_EXTENSION_PLAN)"

normalize-archive-extensions-report:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/normalize-archive-extensions --mode report --root "$(ARCHIVE_EXTENSION_ROOT)" --plan "$(ARCHIVE_EXTENSION_PLAN)"

normalize-archive-extensions-apply:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/normalize-archive-extensions --mode apply --root "$(ARCHIVE_EXTENSION_ROOT)" --plan "$(ARCHIVE_EXTENSION_PLAN)"

normalize-archive-extensions-rollback:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/normalize-archive-extensions --mode rollback --root "$(ARCHIVE_EXTENSION_ROOT)" --plan "$(ARCHIVE_EXTENSION_PLAN)"

inspect-library:
	sh ./scripts/inspect-library.sh

inspect-cbz:
	sh ./scripts/inspect-cbz.sh "$(ARCHIVE)" "$(ENTRY)" "$(PATTERN)"

CBZ_OUTPUT ?=
extract-cbz-entry:
	sh ./scripts/extract-cbz-entry.sh "$(ARCHIVE)" "$(ENTRY)" "$(CBZ_OUTPUT)"

CBZ_AUDIT_REPORT ?=
audit-cbz-image-types:
	bash ./scripts/audit-cbz-image-types.sh "$(CBZ_AUDIT_REPORT)"

ARCHIVE_TRIAGE_PLAN ?=
ARCHIVE_TRIAGE_REGISTER ?= $(HOME)/.local/state/codex/hakuneko-ad-cleanup/archive-error-evidence-reconciliation-20261230.json
ARCHIVE_TRIAGE_DELTA ?=
ARCHIVE_TRIAGE_SAVED_PLAN ?=
ARCHIVE_TRIAGE_PAGE_REPORT_SOURCE ?=
ARCHIVE_TRIAGE_SAVED_PAGE_REPORT ?=
preview-archive-triage-batch:
	test -n "$(ARCHIVE_TRIAGE_PLAN)"
	node ./scripts/record-archive-triage-batch.mjs --mode preview --plan "$(ARCHIVE_TRIAGE_PLAN)" --register "$(ARCHIVE_TRIAGE_REGISTER)" --delta "$(ARCHIVE_TRIAGE_DELTA)" $(if $(ARCHIVE_TRIAGE_SAVED_PLAN),--saved-plan "$(ARCHIVE_TRIAGE_SAVED_PLAN)") $(if $(ARCHIVE_TRIAGE_SAVED_PAGE_REPORT),--saved-page-report "$(ARCHIVE_TRIAGE_SAVED_PAGE_REPORT)")

record-archive-triage-batch:
	test -n "$(ARCHIVE_TRIAGE_PLAN)"
	test -n "$(ARCHIVE_TRIAGE_SAVED_PLAN)"
	test -n "$(ARCHIVE_TRIAGE_PAGE_REPORT_SOURCE)"
	test -n "$(ARCHIVE_TRIAGE_SAVED_PAGE_REPORT)"
	node ./scripts/record-archive-triage-batch.mjs --mode apply --plan "$(ARCHIVE_TRIAGE_PLAN)" --register "$(ARCHIVE_TRIAGE_REGISTER)" --delta "$(ARCHIVE_TRIAGE_DELTA)" --saved-plan "$(ARCHIVE_TRIAGE_SAVED_PLAN)" --page-report-source "$(ARCHIVE_TRIAGE_PAGE_REPORT_SOURCE)" --saved-page-report "$(ARCHIVE_TRIAGE_SAVED_PAGE_REPORT)"

CBZ_INTEGRITY_INPUT ?=
CBZ_INTEGRITY_REPORT ?=
check-cbz-integrity:
	test -n "$(CBZ_INTEGRITY_INPUT)"
	test -n "$(CBZ_INTEGRITY_REPORT)"
	node ./scripts/check-cbz-integrity.mjs "$(CBZ_INTEGRITY_INPUT)" "$(CBZ_INTEGRITY_REPORT)"

test-check-cbz-integrity:
	node --test ./scripts/check-cbz-integrity.test.mjs

ARCHIVE_ERROR_REGISTER ?=
ARCHIVE_ERROR_EVIDENCE_REPORT ?=
ARCHIVE_ERROR_ROOT ?= /media/kyz/sshhlashtor/Manga
audit-archive-error-register:
	test -n "$(ARCHIVE_ERROR_REGISTER)"
	test -n "$(ARCHIVE_ERROR_EVIDENCE_REPORT)"
	go run ./cmd/audit-archive-error-register --register "$(ARCHIVE_ERROR_REGISTER)" --report "$(ARCHIVE_ERROR_EVIDENCE_REPORT)" --root "$(ARCHIVE_ERROR_ROOT)"

test-archive-error-register:
	go test -count=1 ./cmd/audit-archive-error-register

REPAIR_PLAN ?=
DOWNLOAD_ROOT ?=
REPAIR_BACKUP_DIR ?=
repair-cbz-plan:
	go run ./cmd/repair-cbz --plan "$(REPAIR_PLAN)" --root "$(DOWNLOAD_ROOT)"

repair-cbz-apply:
	go run ./cmd/repair-cbz --plan "$(REPAIR_PLAN)" --root "$(DOWNLOAD_ROOT)" --backup "$(REPAIR_BACKUP_DIR)" --apply

refresh-nhentai-metadata:
	go run ./cmd/refresh-nhentai-metadata

refresh-nhentai-metadata-apply:
	go run ./cmd/refresh-nhentai-metadata --apply

backfill-page-counts:
	go run ./cmd/backfill-page-counts

backfill-page-counts-apply:
	go run ./cmd/backfill-page-counts --apply

open-local-firefox:
	sh ./scripts/open-local-firefox.sh
