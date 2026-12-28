.PHONY: test-legacy-archive-audit test-legacy-archive-chapter-report test-legacy-archive-transfer test-canonical-chapter-archive-digest test-canonical-chapter-duplicate-audit test-normalize-archive-extensions

test-legacy-archive-audit:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/audit-legacy-archive-root

test-legacy-archive-chapter-report:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/legacy-archive-chapter-report

test-legacy-archive-transfer:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/legacy-archive-transfer
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./model -run '^TestImportExistingArchiveDoesNotReplaceAnActiveDownload$$'

test-canonical-chapter-archive-digest:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestArchivePageSequenceDigestUsesOrderedImageBytes$$' -count=1

test-canonical-chapter-duplicate-audit:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/canonical-chapter-duplicate-audit

test-normalize-archive-extensions:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/normalize-archive-extensions
