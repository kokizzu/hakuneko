.PHONY: legacy-archive-audit legacy-archive-audit-report legacy-archive-chapter-report legacy-archive-transfer-plan legacy-archive-transfer-report legacy-archive-transfer-list-ready legacy-archive-transfer-list-tracked legacy-archive-transfer-conflict-report legacy-archive-transfer-conflict-apply legacy-archive-transfer-apply legacy-archive-transfer-duplicate-target-report legacy-archive-transfer-tracked-copy-report legacy-archive-transfer-applied-copy-report legacy-archive-transfer-tracked-source-report legacy-archive-transfer-tracked-copy-apply legacy-archive-compare-pair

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

LEGACY_ARCHIVE_PAIR_SOURCE ?=
LEGACY_ARCHIVE_PAIR_TARGET ?=
LEGACY_ARCHIVE_PAIR_REPORT ?=
legacy-archive-compare-pair:
	test -n "$(LEGACY_ARCHIVE_PAIR_SOURCE)"
	test -n "$(LEGACY_ARCHIVE_PAIR_TARGET)"
	test -n "$(LEGACY_ARCHIVE_PAIR_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --compare-exact-archive-pair --source-archive "$(LEGACY_ARCHIVE_PAIR_SOURCE)" --target-archive "$(LEGACY_ARCHIVE_PAIR_TARGET)" --archive-pair-report "$(LEGACY_ARCHIVE_PAIR_REPORT)"

legacy-archive-transfer-tracked-copy-apply:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_REPORT)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --apply-reviewed-tracked-duplicates --tracked-copy-report "$(LEGACY_ARCHIVE_TRANSFER_TRACKED_REPORT)"

legacy-archive-transfer-apply:
	test -n "$(LEGACY_ARCHIVE_TRANSFER_TARGET_ROOT)"
	test -n "$(LEGACY_ARCHIVE_TRANSFER_PLAN)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/legacy-archive-transfer --database "$(LEGACY_ARCHIVE_DATABASE)" --target-root "$(LEGACY_ARCHIVE_TRANSFER_TARGET_ROOT)" --plan "$(LEGACY_ARCHIVE_TRANSFER_PLAN)" --apply-plan --limit "$(LEGACY_ARCHIVE_TRANSFER_LIMIT)"
