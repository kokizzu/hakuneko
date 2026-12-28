.PHONY: seed-manga-ad-image rebuild-reviewed-manga-ad-variants review-manga-ad-variants seed-reviewed-manga-ad-variants review-confirmed-manga-ad-variants seed-confirmed-manga-ad-variants sync-manga-ad-catalog manga-ad-catalog-verify-copies manga-ad-inventory-scan manga-ad-inventory-report manga-ad-cleanup-plan manga-ad-cleanup-reviewed-variants-plan manga-ad-cleanup-review manga-ad-cleanup-apply manga-ad-cleanup-stop manga-ad-cleanup-verify manga-ad-cleanup-restore-one manga-ad-cleanup-restore-all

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

MANGA_AD_REVIEWED_CLEANUP_PLAN ?=
MANGA_AD_REVIEWED_EXPECTED_CONFIRMED ?= 252
MANGA_AD_REVIEWED_EXPECTED_AMBIGUOUS ?= 3
review-confirmed-manga-ad-variants:
	test -n "$(MANGA_AD_DIRECTORY)"
	test -n "$(MANGA_AD_SOURCE_ROOT)"
	test -n "$(MANGA_AD_REVIEWED_CLEANUP_PLAN)"
	go run ./cmd/manga-ad-catalog --database "$(MANGA_AD_DATABASE)" --ads-dir "$(MANGA_AD_DIRECTORY)" --source-root "$(MANGA_AD_SOURCE_ROOT)" --reviewed-cleanup-plan "$(MANGA_AD_REVIEWED_CLEANUP_PLAN)" --review-only

seed-confirmed-manga-ad-variants:
	test -n "$(MANGA_AD_DIRECTORY)"
	test -n "$(MANGA_AD_SOURCE_ROOT)"
	test -n "$(MANGA_AD_REVIEWED_CLEANUP_PLAN)"
	test "$(MANGA_AD_REVIEWED_EXPECTED_CONFIRMED)" = 252
	test "$(MANGA_AD_REVIEWED_EXPECTED_AMBIGUOUS)" = 3
	go run ./cmd/manga-ad-catalog --database "$(MANGA_AD_DATABASE)" --ads-dir "$(MANGA_AD_DIRECTORY)" --source-root "$(MANGA_AD_SOURCE_ROOT)" --reviewed-cleanup-plan "$(MANGA_AD_REVIEWED_CLEANUP_PLAN)" --seed-reviewed-cleanup-plan

MANGA_AD_SOURCE_DIRECTORY ?=
sync-manga-ad-catalog:
	test -n "$(MANGA_AD_SOURCE_DIRECTORY)"
	test -n "$(MANGA_AD_DIRECTORY)"
	go run ./cmd/manga-ad-catalog --sync-from "$(MANGA_AD_SOURCE_DIRECTORY)" --ads-dir "$(MANGA_AD_DIRECTORY)"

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
manga-ad-cleanup-plan:
	go run ./cmd/manga-ad-cleanup --mode plan --database "$(MANGA_AD_DATABASE)" --root "$(MANGA_AD_ROOT)" --inventory "$(MANGA_AD_INVENTORY_PLAN)" --plan "$(MANGA_AD_CLEANUP_PLAN)"

MANGA_AD_REVIEW_EVIDENCE_DIR ?=
MANGA_AD_REVIEWED_VARIANT_PLAN ?=
MANGA_AD_REVIEWED_EXPECTED_CONFIRMED ?= 252
MANGA_AD_REVIEWED_EXPECTED_AMBIGUOUS ?= 3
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
