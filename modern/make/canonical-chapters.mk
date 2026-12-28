.PHONY: canonical-chapter-duplicate-audit canonical-chapter-duplicate-cleanup-plan canonical-chapter-duplicate-cleanup-apply canonical-chapter-duplicate-cleanup-verify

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
