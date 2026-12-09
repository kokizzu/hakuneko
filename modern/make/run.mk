.PHONY: web web-restart web-check inspect-library inspect-cbz audit-cbz-image-types repair-cbz-plan repair-cbz-apply

HAKUNEKO_AUTO_SCAN ?= true
HAKUNEKO_QUEUE_WORKER ?= true

web: build
	HAKUNEKO_AUTO_SCAN="$(HAKUNEKO_AUTO_SCAN)" HAKUNEKO_QUEUE_WORKER="$(HAKUNEKO_QUEUE_WORKER)" sh ./scripts/run-web.sh

web-restart: build
	HAKUNEKO_AUTO_SCAN="$(HAKUNEKO_AUTO_SCAN)" HAKUNEKO_QUEUE_WORKER="$(HAKUNEKO_QUEUE_WORKER)" sh ./scripts/restart-web.sh

web-check: build
	HAKUNEKO_AUTO_SCAN=false HAKUNEKO_ADDR=127.0.0.1:41877 sh ./scripts/run-web.sh

.PHONY: user-service-plan user-service-check user-service-stage user-service-install user-service-install-backend user-service-verify user-service-status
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

inspect-library:
	sh ./scripts/inspect-library.sh

inspect-cbz:
	sh ./scripts/inspect-cbz.sh "$(ARCHIVE)" "$(ENTRY)" "$(PATTERN)"

CBZ_AUDIT_REPORT ?=
audit-cbz-image-types:
	sh ./scripts/audit-cbz-image-types.sh "$(CBZ_AUDIT_REPORT)"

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
