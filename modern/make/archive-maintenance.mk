.PHONY: normalize-archive-extensions-plan normalize-archive-extensions-verify normalize-archive-extensions-report normalize-archive-extensions-apply normalize-archive-extensions-rollback inspect-library inspect-cbz extract-cbz-entry audit-cbz-image-types check-cbz-integrity test-check-cbz-integrity audit-archive-error-register test-archive-error-register repair-cbz-plan repair-cbz-apply refresh-nhentai-metadata refresh-nhentai-metadata-apply backfill-page-counts backfill-page-counts-apply open-local-firefox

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
	sh ./scripts/audit-cbz-image-types.sh "$(CBZ_AUDIT_REPORT)"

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
