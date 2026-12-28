.PHONY: web web-restart web-check user-service-plan user-service-check user-service-stage user-service-install user-service-install-backend user-service-verify user-service-status user-service-journal

HAKUNEKO_AUTO_SCAN ?= true
HAKUNEKO_QUEUE_WORKER ?= true

web: build
	HAKUNEKO_AUTO_SCAN="$(HAKUNEKO_AUTO_SCAN)" HAKUNEKO_QUEUE_WORKER="$(HAKUNEKO_QUEUE_WORKER)" sh ./scripts/run-web.sh

web-restart: build
	HAKUNEKO_AUTO_SCAN="$(HAKUNEKO_AUTO_SCAN)" HAKUNEKO_QUEUE_WORKER="$(HAKUNEKO_QUEUE_WORKER)" sh ./scripts/restart-web.sh

web-check: build
	HAKUNEKO_AUTO_SCAN=false HAKUNEKO_ADDR=127.0.0.1:41877 sh ./scripts/run-web.sh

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
