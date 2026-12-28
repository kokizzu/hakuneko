.PHONY: title-storage-plan title-storage-report title-storage-list title-storage-apply title-storage-verify title-storage-rollback title-storage-verify-rollback

TITLE_STORAGE_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
TITLE_STORAGE_DOWNLOAD_ROOT ?=
TITLE_STORAGE_MANIFEST ?= $(HOME)/.local/state/codex/hakuneko-title-storage/title-storage-migration.sqlite
TITLE_STORAGE_BACKUP ?=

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
