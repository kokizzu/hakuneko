.PHONY: worktree-status verify-sources reset-connector-rate-limit import-bookmarks test-backup-path check-rating-backup-path check-reading-history-backup-path backup-rating-library import-manga-ratings test-reading-history backfill-reading-history-plan backfill-reading-history-apply

worktree-status:
	sh ./scripts/worktree-status.sh

verify-sources:
	sh ./scripts/check-connectors.sh

CONNECTORS ?= asurascans nhentai
reset-connector-rate-limit:
	go run ./cmd/reset-connector-rate-limit $(CONNECTORS)

BOOKMARK_FILE ?=
QUEUE_CONNECTOR ?=
import-bookmarks:
	sh ./scripts/import-bookmarks.sh -file "$(BOOKMARK_FILE)" -queue-connector "$(QUEUE_CONNECTOR)"

RATINGS_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
RATINGS_CSV ?=
RATINGS_BACKUP_MOUNT ?= /media/kyz/wd12tbA
RATINGS_BACKUP_FSTYPE ?= ext4
RATINGS_BACKUP_ROOT ?= $(RATINGS_BACKUP_MOUNT)/idxbackup/hakuneko/_dbBackup
READING_HISTORY_BACKUP ?= $(RATINGS_BACKUP_ROOT)/hakuneko-reading-history-$(shell date +%Y%m%d-%H%M%S).sqlite
RATINGS_BACKUP ?= $(RATINGS_BACKUP_ROOT)/hakuneko-rating-library-$(shell date +%Y%m%d-%H%M%S).sqlite

test-backup-path:
	sh -n ./scripts/title-storage-migration.sh
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./internal/backuppath ./cmd/manga-ratings ./cmd/backfill-reading-history ./cmd/backfill-page-counts ./cmd/refresh-nhentai-metadata

check-rating-backup-path:
	test -n "$(RATINGS_BACKUP)"
	test -d "$(dir $(RATINGS_BACKUP))"
	test "$$(findmnt -rn -T "$(RATINGS_BACKUP_ROOT)" -o TARGET | tail -n 1)" = "$(RATINGS_BACKUP_MOUNT)"
	test "$$(findmnt -rn -T "$(RATINGS_BACKUP_ROOT)" -o FSTYPE | tail -n 1)" = "$(RATINGS_BACKUP_FSTYPE)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/manga-ratings --backup "$(RATINGS_BACKUP)" --check-backup-path

check-reading-history-backup-path:
	test -n "$(READING_HISTORY_BACKUP)"
	test -d "$(dir $(READING_HISTORY_BACKUP))"
	test "$$(findmnt -rn -T "$(RATINGS_BACKUP_ROOT)" -o TARGET | tail -n 1)" = "$(RATINGS_BACKUP_MOUNT)"
	test "$$(findmnt -rn -T "$(RATINGS_BACKUP_ROOT)" -o FSTYPE | tail -n 1)" = "$(RATINGS_BACKUP_FSTYPE)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/manga-ratings --backup "$(READING_HISTORY_BACKUP)" --check-backup-path

backup-rating-library: check-rating-backup-path
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/manga-ratings --database "$(RATINGS_DATABASE)" --backup "$(RATINGS_BACKUP)" --backup-only

import-manga-ratings: check-rating-backup-path
	test -n "$(RATINGS_CSV)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/manga-ratings --database "$(RATINGS_DATABASE)" --backup "$(RATINGS_BACKUP)" --csv "$(RATINGS_CSV)"

READING_HISTORY_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
READING_HISTORY_SOURCE ?= $(HOME)/.config/hakuneko-desktop/hakuneko.chaptermarks
READING_HISTORY_PLAN ?= $(HOME)/.local/state/codex/hakuneko-reading-history/plan.json
test-reading-history:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./cmd/backfill-reading-history ./model -run '^(TestBuildPlanBackfillsOnlyLaterMappedMarkers|TestBuildPlanSkipsAmbiguousLegacyChapterTitles|TestResolveLegacyChapterPrefersExactIDAndExactTitle|TestScalarStringAcceptsJSONStringAndNumber|TestBackfillReadingProgressIsIdempotentAndOptimistic|TestBackfillReadStatusRequiresExistingChapterCompletion)$$'

backfill-reading-history-plan:
	go run ./cmd/backfill-reading-history --database "$(READING_HISTORY_DATABASE)" --source "$(READING_HISTORY_SOURCE)" --plan-output "$(READING_HISTORY_PLAN)"

backfill-reading-history-apply: check-reading-history-backup-path
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/manga-ratings --database "$(READING_HISTORY_DATABASE)" --backup "$(READING_HISTORY_BACKUP)" --backup-only
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/backfill-reading-history --database "$(READING_HISTORY_DATABASE)" --source "$(READING_HISTORY_SOURCE)" --plan "$(READING_HISTORY_PLAN)" --backup "$(READING_HISTORY_BACKUP)" --apply
