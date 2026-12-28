.PHONY: web web-restart web-check inspect-library inspect-cbz extract-cbz-entry audit-cbz-image-types check-cbz-integrity repair-cbz-plan repair-cbz-apply seed-manga-ad-image rebuild-reviewed-manga-ad-variants review-manga-ad-variants seed-reviewed-manga-ad-variants manga-ad-inventory-scan manga-ad-inventory-report legacy-archive-audit legacy-archive-audit-report legacy-archive-chapter-report legacy-archive-transfer-plan legacy-archive-transfer-report legacy-archive-transfer-list-ready legacy-archive-transfer-list-tracked legacy-archive-transfer-conflict-report legacy-archive-transfer-conflict-apply legacy-archive-transfer-apply legacy-archive-transfer-duplicate-target-report legacy-archive-transfer-tracked-copy-report legacy-archive-transfer-applied-copy-report legacy-archive-transfer-tracked-source-report legacy-archive-transfer-tracked-copy-apply normalize-archive-extensions-plan normalize-archive-extensions-verify normalize-archive-extensions-report normalize-archive-extensions-apply normalize-archive-extensions-rollback canonical-chapter-duplicate-audit canonical-chapter-duplicate-cleanup-plan canonical-chapter-duplicate-cleanup-apply canonical-chapter-duplicate-cleanup-verify

HAKUNEKO_AUTO_SCAN ?= true
HAKUNEKO_QUEUE_WORKER ?= true

web: build
	HAKUNEKO_AUTO_SCAN="$(HAKUNEKO_AUTO_SCAN)" HAKUNEKO_QUEUE_WORKER="$(HAKUNEKO_QUEUE_WORKER)" sh ./scripts/run-web.sh

web-restart: build
	HAKUNEKO_AUTO_SCAN="$(HAKUNEKO_AUTO_SCAN)" HAKUNEKO_QUEUE_WORKER="$(HAKUNEKO_QUEUE_WORKER)" sh ./scripts/restart-web.sh

web-check: build
	HAKUNEKO_AUTO_SCAN=false HAKUNEKO_ADDR=127.0.0.1:41877 sh ./scripts/run-web.sh

.PHONY: user-service-plan user-service-check user-service-stage user-service-install user-service-install-backend user-service-verify user-service-status user-service-journal
TITLE_STORAGE_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
TITLE_STORAGE_DOWNLOAD_ROOT ?=
TITLE_STORAGE_MANIFEST ?= $(HOME)/.local/state/codex/hakuneko-title-storage/title-storage-migration.sqlite
TITLE_STORAGE_BACKUP ?=

user-service-plan:
	sh ./scripts/user-service.sh plan

user-service-check:
	sh -n ./scripts/user-service.sh
	sh ./scripts/user-service.sh check
	sh ./scripts/user-service.sh plan

user-service-stage: build
	sh ./scripts/user-service.sh stage

user-service-install: user-service-stage
	sh ./scripts/user-service.sh activate

user-service-install-backend: go-build
	sh ./scripts/user-service.sh stage
	sh ./scripts/user-service.sh activate

user-service-verify:
	sh ./scripts/user-service.sh verify

user-service-status:
	sh ./scripts/user-service.sh status

user-service-journal:
	sh ./scripts/user-service.sh journal

.PHONY: title-storage-plan title-storage-report title-storage-list title-storage-apply title-storage-verify title-storage-rollback title-storage-verify-rollback
title-storage-plan:
	test -n "$(TITLE_STORAGE_DOWNLOAD_ROOT)"
	go run ./cmd/migrate-title-storage --mode plan --database "$(TITLE_STORAGE_DATABASE)" --download-root "$(TITLE_STORAGE_DOWNLOAD_ROOT)" --manifest "$(TITLE_STORAGE_MANIFEST)"

title-storage-report:
	test -n "$(TITLE_STORAGE_DOWNLOAD_ROOT)"
	go run ./cmd/migrate-title-storage --mode report --database "$(TITLE_STORAGE_DATABASE)" --download-root "$(TITLE_STORAGE_DOWNLOAD_ROOT)" --manifest "$(TITLE_STORAGE_MANIFEST)"

title-storage-list:
	test -n "$(TITLE_STORAGE_DOWNLOAD_ROOT)"
	go run ./cmd/migrate-title-storage --mode list --database "$(TITLE_STORAGE_DATABASE)" --download-root "$(TITLE_STORAGE_DOWNLOAD_ROOT)" --manifest "$(TITLE_STORAGE_MANIFEST)"

title-storage-apply:
	test -n "$(TITLE_STORAGE_DOWNLOAD_ROOT)"
	test -n "$(TITLE_STORAGE_BACKUP)"
	sh ./scripts/title-storage-migration.sh apply "$(TITLE_STORAGE_DATABASE)" "$(TITLE_STORAGE_DOWNLOAD_ROOT)" "$(TITLE_STORAGE_MANIFEST)" "$(TITLE_STORAGE_BACKUP)"

title-storage-verify:
	test -n "$(TITLE_STORAGE_DOWNLOAD_ROOT)"
	go run ./cmd/migrate-title-storage --mode verify --database "$(TITLE_STORAGE_DATABASE)" --download-root "$(TITLE_STORAGE_DOWNLOAD_ROOT)" --manifest "$(TITLE_STORAGE_MANIFEST)"

title-storage-rollback:
	test -n "$(TITLE_STORAGE_DOWNLOAD_ROOT)"
	test -n "$(TITLE_STORAGE_BACKUP)"
	sh ./scripts/title-storage-migration.sh rollback "$(TITLE_STORAGE_DATABASE)" "$(TITLE_STORAGE_DOWNLOAD_ROOT)" "$(TITLE_STORAGE_MANIFEST)" "$(TITLE_STORAGE_BACKUP)"

title-storage-verify-rollback:
	test -n "$(TITLE_STORAGE_DOWNLOAD_ROOT)"
	go run ./cmd/migrate-title-storage --mode verify-rollback --database "$(TITLE_STORAGE_DATABASE)" --download-root "$(TITLE_STORAGE_DOWNLOAD_ROOT)" --manifest "$(TITLE_STORAGE_MANIFEST)"

LEGACY_ARCHIVE_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
LEGACY_ARCHIVE_ROOT ?=
LEGACY_ARCHIVE_MANIFEST ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-audit.sqlite
legacy-archive-audit:
	test -n "$(LEGACY_ARCHIVE_ROOT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/audit-legacy-archive-root --database "$(LEGACY_ARCHIVE_DATABASE)" --source-root "$(LEGACY_ARCHIVE_ROOT)" --manifest "$(LEGACY_ARCHIVE_MANIFEST)"

LEGACY_ARCHIVE_REPORT_MANIFEST ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-audit-20261222-v2.sqlite
legacy-archive-audit-report:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/audit-legacy-archive-root --report-manifest "$(LEGACY_ARCHIVE_REPORT_MANIFEST)"

LEGACY_ARCHIVE_CHAPTER_MANIFEST ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-audit-20261222-v2.sqlite
legacy-archive-chapter-report:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-chapter-report --database "$(LEGACY_ARCHIVE_DATABASE)" --audit-manifest "$(LEGACY_ARCHIVE_CHAPTER_MANIFEST)"

LEGACY_ARCHIVE_TRANSFER_TARGET_ROOT ?=
LEGACY_ARCHIVE_TRANSFER_PLAN ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-transfer-plan-20261222-v2.sqlite
LEGACY_ARCHIVE_TRANSFER_LIMIT ?= 0
LEGACY_ARCHIVE_TRANSFER_EXCLUDE_SOURCE ?=
LEGACY_ARCHIVE_TRANSFER_TITLE_ID ?=
legacy-archive-transfer-plan:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TARGET_ROOT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --database "$(LEGACY_ARCHIVE_DATABASE)" --audit-manifest "$(LEGACY_ARCHIVE_CHAPTER_MANIFEST)" --target-root "$(LEGACY_ARCHIVE_TRANSFER_TARGET_ROOT)" --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --exclude-source-path "$(LEGACY_ARCHIVE_TRANSFER_EXCLUDE_SOURCE)" --canonical-title-id "$(LEGACY_ARCHIVE_TRANSFER_TITLE_ID)"

legacy-archive-transfer-report:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --report-plan

legacy-archive-transfer-list-ready:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --list-pending-ready

LEGACY_ARCHIVE_TRANSFER_TRACKED_LIMIT ?= 25
LEGACY_ARCHIVE_TRANSFER_TRACKED_OFFSET ?= 0
legacy-archive-transfer-list-tracked:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --list-pending-tracked --tracked-limit "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_LIMIT)" --tracked-offset "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_OFFSET)"

legacy-archive-transfer-conflict-report:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --compare-conflicts

LEGACY_ARCHIVE_TRANSFER_DUPLICATE_TARGET_REPORT ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-duplicate-target-page-comparison-20261223.json
legacy-archive-transfer-duplicate-target-report:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_DUPLICATE_TARGET_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --compare-duplicate-targets --duplicate-target-report "$(LEGACY_ARCHIVE_TRANSFER_DUPLICATE_TARGET_REPORT)"

LEGACY_ARCHIVE_TRANSFER_CONFLICT_REPORT ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-conflict-page-comparison-20261222-v2.json
legacy-archive-transfer-conflict-apply:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_CONFLICT_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --conflict-report "$(LEGACY_ARCHIVE_TRANSFER_CONFLICT_REPORT)" --apply-reviewed-conflicts

LEGACY_ARCHIVE_TRANSFER_TRACKED_REPORT ?= $(LEGACY_ARCHIVE_TRANSFER_PLAN).tracked-copies.json
legacy-archive-transfer-tracked-copy-report:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --compare-tracked-copies --tracked-copy-report "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_REPORT)"

LEGACY_ARCHIVE_TRANSFER_APPLIED_REPORT ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-transfer-plan-20261222-v2.applied-transfers.json
legacy-archive-transfer-applied-copy-report:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_APPLIED_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --compare-applied-transfers --tracked-copy-report "$(LEGACY_ARCHIVE_TRANSFER_APPLIED_REPORT)"

LEGACY_ARCHIVE_TRANSFER_TRACKED_SOURCE ?=
LEGACY_ARCHIVE_TRANSFER_TRACKED_SOURCE_REPORT ?= $(HOME)/.local/state/codex/hakuneko-title-storage/legacy-archive-tracked-source-comparison-20261223.json
legacy-archive-transfer-tracked-source-report:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_SOURCE)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_SOURCE_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --compare-tracked-copies --tracked-source-path "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_SOURCE)" --tracked-copy-report "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_SOURCE_REPORT)"

legacy-archive-transfer-tracked-copy-apply:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --apply-reviewed-tracked-duplicates --tracked-copy-report "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_REPORT)"

legacy-archive-transfer-apply:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TARGET_ROOT)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --database "$(LEGACY_ARCHIVE_DATABASE)" --target-root "$(LEGACY_ARCHIVE_TRANSFER_TARGET_ROOT)" --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --apply-plan --limit "$(LEGACY_ARCHIVE_TRANSFER_LIMIT)"

CANONICAL_CHAPTER_DUPLICATE_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
CANONICAL_CHAPTER_DUPLICATE_ROOT ?= /media/kyz/sshhlashtor/Manga
CANONICAL_CHAPTER_DUPLICATE_REPORT ?= $(HOME)/.local/state/codex/hakuneko-title-storage/canonical-chapter-duplicates-20261223-v1.json
CANONICAL_CHAPTER_DUPLICATE_TITLE_ID ?=
canonical-chapter-duplicate-audit:
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/canonical-chapter-duplicate-audit --database "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)" --download-root "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)" --canonical-title-id "$(CANONICAL_CHAPTER_DUPLICATE_TITLE_ID)" --report "$(CANONICAL_CHAPTER_DUPLICATE_REPORT)"

CANONICAL_CHAPTER_DUPLICATE_PLAN ?= $(HOME)/.local/state/codex/hakuneko-title-storage/canonical-chapter-duplicate-cleanup-plan-20261223-v1.json
canonical-chapter-duplicate-cleanup-plan:
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_REPORT)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/canonical-chapter-duplicate-audit --database "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)" --download-root "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)" --plan-from-report "$(CANONICAL_CHAPTER_DUPLICATE_REPORT)" --plan "$(CANONICAL_CHAPTER_DUPLICATE_PLAN)"

canonical-chapter-duplicate-cleanup-apply:
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/canonical-chapter-duplicate-audit --database "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)" --download-root "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)" --plan "$(CANONICAL_CHAPTER_DUPLICATE_PLAN)" --apply-plan

canonical-chapter-duplicate-cleanup-verify:
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)"
	test -n "$(CANONICAL_CHAPTER_DUPLICATE_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/canonical-chapter-duplicate-audit --database "$(CANONICAL_CHAPTER_DUPLICATE_DATABASE)" --download-root "$(CANONICAL_CHAPTER_DUPLICATE_ROOT)" --plan "$(CANONICAL_CHAPTER_DUPLICATE_PLAN)" --verify-plan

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

MANGA_AD_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
MANGA_AD_DIRECTORY ?=
MANGA_AD_SAMPLE ?=
MANGA_AD_DESCRIPTION ?= Translator or fansubber promotional image confirmed from the user-provided example
MANGA_AD_SOURCE ?=
MANGA_AD_EVIDENCE ?= provided example image inspected by the user and assistant
seed-manga-ad-image:
	test -n "$(MANGA_AD_DIRECTORY)"
	test -n "$(MANGA_AD_SAMPLE)"
	go run ./cmd/manga-ad-catalog --database "$(MANGA_AD_DATABASE)" --ads-dir "$(MANGA_AD_DIRECTORY)" --sample "$(MANGA_AD_SAMPLE)" --description "$(MANGA_AD_DESCRIPTION)" --source "$(MANGA_AD_SOURCE)" --evidence "$(MANGA_AD_EVIDENCE)"

MANGA_AD_REVIEWED_VARIANTS_PLAN ?=
MANGA_AD_SOURCE_ROOT ?=
MANGA_AD_REBUILT_VARIANTS_PLAN ?=
MANGA_AD_REVALIDATION_REPORT ?=
rebuild-reviewed-manga-ad-variants:
	test -n "$(MANGA_AD_SOURCE_ROOT)"
	test -n "$(MANGA_AD_DIRECTORY)"
	test -n "$(MANGA_AD_REVIEWED_VARIANTS_PLAN)"
	test -n "$(MANGA_AD_REBUILT_VARIANTS_PLAN)"
	test -n "$(MANGA_AD_REVALIDATION_REPORT)"
	go run ./cmd/manga-ad-catalog --ads-dir "$(MANGA_AD_DIRECTORY)" --source-root "$(MANGA_AD_SOURCE_ROOT)" --rebuild-reviewed-variants-plan "$(MANGA_AD_REVIEWED_VARIANTS_PLAN)" --rebuilt-variants-plan-output "$(MANGA_AD_REBUILT_VARIANTS_PLAN)" --revalidation-report "$(MANGA_AD_REVALIDATION_REPORT)"

review-manga-ad-variants:
	test -n "$(MANGA_AD_DIRECTORY)"
	test -n "$(MANGA_AD_REVIEWED_VARIANTS_PLAN)"
	test -n "$(MANGA_AD_SOURCE_ROOT)"
	go run ./cmd/manga-ad-catalog --database "$(MANGA_AD_DATABASE)" --ads-dir "$(MANGA_AD_DIRECTORY)" --source-root "$(MANGA_AD_SOURCE_ROOT)" --reviewed-variants-plan "$(MANGA_AD_REVIEWED_VARIANTS_PLAN)" --review-only

seed-reviewed-manga-ad-variants:
	test -n "$(MANGA_AD_DIRECTORY)"
	test -n "$(MANGA_AD_REVIEWED_VARIANTS_PLAN)"
	test -n "$(MANGA_AD_SOURCE_ROOT)"
	go run ./cmd/manga-ad-catalog --database "$(MANGA_AD_DATABASE)" --ads-dir "$(MANGA_AD_DIRECTORY)" --source-root "$(MANGA_AD_SOURCE_ROOT)" --reviewed-variants-plan "$(MANGA_AD_REVIEWED_VARIANTS_PLAN)"

MANGA_AD_SOURCE_DIRECTORY ?=
.PHONY: sync-manga-ad-catalog
sync-manga-ad-catalog:
	test -n "$(MANGA_AD_SOURCE_DIRECTORY)"
	test -n "$(MANGA_AD_DIRECTORY)"
	go run ./cmd/manga-ad-catalog --sync-from "$(MANGA_AD_SOURCE_DIRECTORY)" --ads-dir "$(MANGA_AD_DIRECTORY)"

.PHONY: manga-ad-catalog-verify-copies
manga-ad-catalog-verify-copies:
	test -n "$(MANGA_AD_DIRECTORY)"
	go run ./cmd/manga-ad-catalog --ads-dir "$(MANGA_AD_DIRECTORY)" --verify-copies

MANGA_AD_ROOT ?= /media/kyz/sshhlashtor/Manga
MANGA_AD_INVENTORY ?= $(HOME)/.local/state/codex/hakuneko-ad-cleanup/inventory.sqlite
MANGA_AD_INVENTORY_PLAN ?= $(HOME)/.local/state/codex/hakuneko-ad-cleanup/inventory-plan.json
MANGA_AD_EXCLUDE_TITLE ?=
MANGA_AD_INCLUDE_PATH ?=
MANGA_AD_LIMIT ?= 0
MANGA_AD_PROGRESS_EVERY ?= 250
MANGA_AD_SCAN_WORKERS ?= 4
manga-ad-inventory-scan:
	go run ./cmd/manga-ad-inventory --mode scan --database "$(MANGA_AD_DATABASE)" --inventory "$(MANGA_AD_INVENTORY)" --root "$(MANGA_AD_ROOT)" --plan "$(MANGA_AD_INVENTORY_PLAN)" --exclude-title "$(MANGA_AD_EXCLUDE_TITLE)" --include-path "$(MANGA_AD_INCLUDE_PATH)" --limit "$(MANGA_AD_LIMIT)" --progress-every "$(MANGA_AD_PROGRESS_EVERY)" --workers "$(MANGA_AD_SCAN_WORKERS)"

manga-ad-inventory-report:
	go run ./cmd/manga-ad-inventory --mode report --database "$(MANGA_AD_DATABASE)" --inventory "$(MANGA_AD_INVENTORY)" --root "$(MANGA_AD_ROOT)" --plan "$(MANGA_AD_INVENTORY_PLAN)" --exclude-title "$(MANGA_AD_EXCLUDE_TITLE)" --include-path "$(MANGA_AD_INCLUDE_PATH)"

MANGA_AD_CLEANUP_PLAN ?= $(HOME)/.local/state/codex/hakuneko-ad-cleanup/removal-plan.json
.PHONY: manga-ad-cleanup-plan manga-ad-cleanup-review manga-ad-cleanup-apply manga-ad-cleanup-stop manga-ad-cleanup-verify manga-ad-cleanup-restore-one manga-ad-cleanup-restore-all
manga-ad-cleanup-plan:
	go run ./cmd/manga-ad-cleanup --mode plan --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --inventory "$(MANGA_AD_INVENTORY_PLAN)" --plan "$(MANGA_AD_CLEANUP_PLAN)"

MANGA_AD_REVIEW_EVIDENCE_DIR ?=
MANGA_AD_REVIEWED_VARIANT_PLAN ?=
MANGA_AD_REVIEWED_EXPECTED_CONFIRMED ?=252
MANGA_AD_REVIEWED_EXPECTED_AMBIGUOUS ?=3
.PHONY: manga-ad-cleanup-reviewed-variants-plan
manga-ad-cleanup-reviewed-variants-plan:
	test -n "$(MANGA_AD_REVIEW_EVIDENCE_DIR)"
	test -n "$(MANGA_AD_REVIEWED_VARIANT_PLAN)"
	go run ./cmd/manga-ad-cleanup --mode reviewed-variants-plan --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --inventory "$(MANGA_AD_INVENTORY_PLAN)" --plan "$(MANGA_AD_REVIEWED_VARIANT_PLAN)" --review-evidence-dir "$(MANGA_AD_REVIEW_EVIDENCE_DIR)" --expected-confirmed "$(MANGA_AD_REVIEWED_EXPECTED_CONFIRMED)" --expected-ambiguous "$(MANGA_AD_REVIEWED_EXPECTED_AMBIGUOUS)"

manga-ad-cleanup-review:
	go run ./cmd/manga-ad-cleanup --mode review --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --inventory "$(MANGA_AD_INVENTORY_PLAN)" --plan "$(MANGA_AD_CLEANUP_PLAN)"

manga-ad-cleanup-apply:
	go run ./cmd/manga-ad-cleanup --mode apply --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --inventory "$(MANGA_AD_INVENTORY_PLAN)" --plan "$(MANGA_AD_CLEANUP_PLAN)"

MANGA_AD_CLEANUP_STOP_PLAN ?=
manga-ad-cleanup-stop:
	test -n "$(MANGA_AD_CLEANUP_STOP_PLAN)"
	node ./scripts/stop-manga-ad-cleanup.mjs "$(MANGA_AD_CLEANUP_STOP_PLAN)" "$(MANGA_AD_DATABASE)" "$(MANGA_AD_ROOT)" "$(MANGA_AD_INVENTORY_PLAN)"

manga-ad-cleanup-verify:
	go run ./cmd/manga-ad-cleanup --mode verify --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --plan "$(MANGA_AD_CLEANUP_PLAN)"

MANGA_AD_RESTORE_ARCHIVE ?=
manga-ad-cleanup-restore-one:
	test -n "$(MANGA_AD_RESTORE_ARCHIVE)"
	go run ./cmd/manga-ad-cleanup --mode restore --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --archive "$(MANGA_AD_RESTORE_ARCHIVE)"

manga-ad-cleanup-restore-all:
	go run ./cmd/manga-ad-cleanup --mode restore --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --all

CBZ_AUDIT_REPORT ?=
audit-cbz-image-types:
	sh ./scripts/audit-cbz-image-types.sh "$(CBZ_AUDIT_REPORT)"

CBZ_INTEGRITY_INPUT ?=
CBZ_INTEGRITY_REPORT ?=
check-cbz-integrity:
	test -n "$(CBZ_INTEGRITY_INPUT)"
	test -n "$(CBZ_INTEGRITY_REPORT)"
	node ./scripts/check-cbz-integrity.mjs "$(CBZ_INTEGRITY_INPUT)" "$(CBZ_INTEGRITY_REPORT)"

REPAIR_PLAN ?=
DOWNLOAD_ROOT ?=
REPAIR_BACKUP_DIR ?=
repair-cbz-plan:
	go run ./cmd/repair-cbz --plan "$(REPAIR_PLAN)" --root "$(DOWNLOAD_ROOT)"

repair-cbz-apply:
	go run ./cmd/repair-cbz --plan "$(REPAIR_PLAN)" --root "$(DOWNLOAD_ROOT)" --backup "$(REPAIR_BACKUP_DIR)" --apply

.PHONY: refresh-nhentai-metadata refresh-nhentai-metadata-apply backfill-page-counts backfill-page-counts-apply
refresh-nhentai-metadata:
	go run ./cmd/refresh-nhentai-metadata

refresh-nhentai-metadata-apply:
	go run ./cmd/refresh-nhentai-metadata --apply

backfill-page-counts:
	go run ./cmd/backfill-page-counts

backfill-page-counts-apply:
	go run ./cmd/backfill-page-counts --apply

.PHONY: open-local-firefox
open-local-firefox:
	sh ./scripts/open-local-firefox.sh
