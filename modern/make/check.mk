.PHONY: test test-reader test-ocecomic test-asurascans test-comicextra test-ysk-comics test-xoxocomic test-comizy test-cover test-manga-chapter-cache test-existing-download-importer test-sqlite-write-lock test-faulty-connectors test-bookmark-rollup test-bookmark-sorting test-bookmark-title-update test-catalog test-source-url-canonicalization test-legacy-archive-audit test-legacy-archive-chapter-report test-legacy-archive-transfer test-normalize-archive-extensions test-canonical-chapter-duplicate-audit verify-http verify-built-http verify-sources

test:
	sh ./scripts/test.sh

test-reader:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./presentation -run '^Test.*Reader'
	cd svelte && node --test ./src/lib/reader-state.test.js

test-ocecomic:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestOceComic'

test-asurascans:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^(TestAsura|TestRekeyAsuraChapterAgeLabels)' -count=1

.PHONY: test-mangak test-mangafire
test-mangak:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestMangaK' -count=1

test-mangafire:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestMangaFire' -count=1

test-ysk-comics:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestYSKComics' -count=1

test-xoxocomic:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestXoxocomic' -count=1

test-comizy:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^(TestComizy.*|TestBookmarkFromSupportedMangaURLs|TestAvailableSourcesDescribeRegisteredConnectors)$$' -count=1

test-catalog:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestAdditionalSiteCatalogSearchAdapters$$' -count=1

test-comicextra:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestComicExtraReportsJavaScriptInterstitial$$' -count=1

test-existing-download-importer:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain ./model -run '^(TestExistingDownloadsImporterSkipsCanonicalVariantContainer|TestForgetDownloadedChapterMappingRefusesChapterStateReferences|TestQueueMangaChaptersRecoversLegacyTitlePrefixedArchive)$$'

test-sqlite-write-lock:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./model -run '^TestStoreWriteTransactionsAcquireImmediateLock$$'

test-cover:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain ./model ./presentation -run '^(TestCompareChapterTitlesUsesNaturalNumbers|TestFetchMangaCoverImageUsesFirstNaturalChapterWithoutChangingBookmark|TestFetchMangaCoverImageIgnoresStaleCachedChaptersWhenLiveTitleIsMissing|TestFetchMangaCoverImageUsesDownloadedFirstChapterWithoutNetwork|TestFetchMangaChapterCoverImageUsesTitleKeyForDownloadedChapter|TestFetchMangaCoverImageFallsBackToDownloadedChapterWhenFirstChapterHasNoPages|TestFetchMangaCoverImageSkipsConfirmedAdvertisementPage|TestEncodeCoverJPEGResizesToThumbnailBounds|TestCoverSourceDimensionsAcceptsReportedHighResolutionPage|TestEncodeCoverJPEGCropsVeryTallCoverAtTop|TestEncodeCoverJPEGRejectsNonImageData|TestMangaCoverRouteServesCachedCoverWithoutUpstreamRequest|TestMangaCoverRouteServesDownloadedChapterSelectedByTitleKey|TestDownloadedAdPageInvalidatesCachedMangaCover|TestMangaCoverBackfillUsesLocalArchiveAndPreservesReadProgress|TestMangaCoverBackfillTriesLinkedSourceAfterPrimaryFailure|TestCoverCacheExpiresAndMissingSourcesAreRecognized|TestChapterArchiveFilenameTruncatesLongTitlesWithoutCollisions|TestScannerDownloadsChapterWithLongTitleUsingBoundedFilename)$$'

test-manga-chapter-cache:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./presentation -run '^(TestMangaChapterRoute(CanReturnCachedChaptersWithoutWaitingForSource|DeduplicatesSameTitleKeyAndKeepsQueueAndReadState|FallsBackToSQLiteSourceCache|NormalizesCachedAsuraAgeLabelBeforeMatchingDownload)|TestMangaDotCachedChapterNumberAliasesMismatchedSourceTitle|TestMangaDotCachedEpisodeAliasesDownloadedChapterWithoutLosingReaderKey|TestMangaDotEpisodeChapterAliasIsSourceAndLanguageScoped)$$' -count=1
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestMangaDotListsCompleteEnglishChapterAPI$$' -count=1
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./model -run '^Test(StoreMigrationPreservesChapterCacheAndAddsChapterNumber|ReplaceChapterCacheReplacesOnlyThatMangasSourceList)$$' -count=1

.PHONY: test-manga-ad-filter
test-manga-ad-filter:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain ./model ./presentation -run '^(TestWriteCBZWithAdFilterSkipsExactConfirmedImageAndCountsRetainedPages|TestWriteCBZWithAdFilterDoesNotInstallArchiveWhenRestoreRecordFails|TestScannerSkipsConfirmedAdPageUpdatesCountsCoverAndRestoreManifest|TestFetchMangaCoverImageSkipsConfirmedAdvertisementPage|TestDownloadedAdPageInvalidatesCachedMangaCover)$$'

.PHONY: test-manga-ad-inventory test-manga-ad-inventory-race
test-manga-ad-inventory:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/manga-ad-inventory

test-manga-ad-inventory-race:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -race -count=1 ./cmd/manga-ad-inventory

.PHONY: test-manga-ad-cleanup
test-manga-ad-cleanup:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/manga-ad-cleanup
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./domain -run '^TestAppendAdImageRestoreRecordsRebasesEarlierPendingRemoval$$'

.PHONY: test-manga-ad-cleanup-stop
test-manga-ad-cleanup-stop:
	node --test ./scripts/stop-manga-ad-cleanup.test.mjs

.PHONY: test-manga-ad-catalog
test-manga-ad-catalog:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/manga-ad-catalog

test-faulty-connectors:
	node --test ./scripts/faulty-connectors.test.mjs

test-bookmark-rollup:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain ./presentation -run '^(TestNormalizeChapterTitle|TestRekeyDownloadedChaptersPreservesDecimalReadState|TestBookmark(Rollup|ChapterSet))'

test-bookmark-sorting:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./presentation -run '^TestSortBookmarksDownloadedRatioThenPageCount$$'

test-bookmark-title-update:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./model -run '^TestUpdateBookmarkTitleIfExpectedPreservesDownloadAndReadState$$'
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/update-bookmark-title

test-source-url-canonicalization:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^(TestBookmarkFromSupportedMangaURLs|TestBookmarkFromMangaDexURLsUseStableUUIDIdentity|TestCanonicalMangaDexMangaIDNormalizesRawAndURLForms)$$' -count=1

test-legacy-archive-audit:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/audit-legacy-archive-root

test-legacy-archive-chapter-report:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/legacy-archive-chapter-report

test-legacy-archive-transfer:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/legacy-archive-transfer
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./model -run '^TestImportExistingArchiveDoesNotReplaceAnActiveDownload$$'

.PHONY: test-canonical-chapter-archive-digest
test-canonical-chapter-archive-digest:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^TestArchivePageSequenceDigestUsesOrderedImageBytes$$' -count=1

test-canonical-chapter-duplicate-audit:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/canonical-chapter-duplicate-audit

test-normalize-archive-extensions:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/normalize-archive-extensions

verify-http: verify-built-http

verify-built-http: build
	node ./scripts/smoke-built-http.mjs

.PHONY: verify-running-http verify-running-reader
verify-running-http:
	node ./scripts/smoke-http.mjs

verify-running-reader:
	node ./scripts/verify-reader-cases.mjs

.PHONY: inspect-running-status
inspect-running-status:
	node ./scripts/inspect-running-status.mjs

.PHONY: retry-failed-plan retry-failed-apply retry-failed-clean-plan test-retry-failed
RETRY_CONNECTOR ?=
RETRY_ERROR_PREFIX ?= no page images found
RETRY_ERROR_CONTAINS ?=
RETRY_PLAN ?=
RETRY_ARCHIVE ?=
retry-failed-plan:
	node ./scripts/retry-verified-failures.mjs plan "$(RETRY_CONNECTOR)" "$(RETRY_ERROR_PREFIX)" "$(RETRY_ERROR_CONTAINS)" "$(RETRY_PLAN)"

retry-failed-apply:
	node ./scripts/retry-verified-failures.mjs apply "$(RETRY_PLAN)"

retry-failed-clean-plan:
	node ./scripts/retry-verified-failures.mjs archive-clean "$(RETRY_PLAN)" "$(RETRY_ARCHIVE)"

test-retry-failed:
	node --test ./scripts/retry-verified-failures.test.mjs

.PHONY: queue-skip-plan queue-skip-apply test-queue-skip
QUEUE_SKIP_INPUT ?=
QUEUE_SKIP_PLAN ?=
queue-skip-plan:
	node ./scripts/skip-verified-queue.mjs plan "$(QUEUE_SKIP_INPUT)" "$(QUEUE_SKIP_PLAN)"

queue-skip-apply:
	node ./scripts/skip-verified-queue.mjs apply "$(QUEUE_SKIP_PLAN)"

test-queue-skip:
	node --test ./scripts/skip-verified-queue.test.mjs

.PHONY: canonical-source-link-plan canonical-source-link-apply test-canonical-source-link
CANONICAL_SOURCE_LINK_INPUT ?=
CANONICAL_SOURCE_LINK_PLAN ?=
canonical-source-link-plan:
	node ./scripts/link-canonical-source.mjs plan "$(CANONICAL_SOURCE_LINK_INPUT)" "$(CANONICAL_SOURCE_LINK_PLAN)"

canonical-source-link-apply:
	node ./scripts/link-canonical-source.mjs apply "$(CANONICAL_SOURCE_LINK_PLAN)"

test-canonical-source-link:
	node --test ./scripts/link-canonical-source.test.mjs

.PHONY: faulty-connectors-plan faulty-connectors-apply
FAULTY_CONNECTOR_PLAN ?= /tmp/hakuneko-faulty-connectors-plan.json
faulty-connectors-plan:
	node ./scripts/faulty-connectors.mjs plan "$(FAULTY_CONNECTOR_PLAN)"

faulty-connectors-apply:
	node ./scripts/faulty-connectors.mjs apply "$(FAULTY_CONNECTOR_PLAN)"

.PHONY: worktree-status
worktree-status:
	sh ./scripts/worktree-status.sh

verify-sources:
	sh ./scripts/check-connectors.sh

.PHONY: reset-connector-rate-limit
CONNECTORS ?= asurascans nhentai
reset-connector-rate-limit:
	go run ./cmd/reset-connector-rate-limit $(CONNECTORS)

.PHONY: import-bookmarks
BOOKMARK_FILE ?=
QUEUE_CONNECTOR ?=
import-bookmarks:
	sh ./scripts/import-bookmarks.sh -file "$(BOOKMARK_FILE)" -queue-connector "$(QUEUE_CONNECTOR)"

.PHONY: backup-rating-library import-manga-ratings
RATINGS_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
RATINGS_CSV ?=
RATINGS_BACKUP_MOUNT ?= /media/kyz/wd12tbA
RATINGS_BACKUP_FSTYPE ?= ext4
RATINGS_BACKUP_ROOT ?= $(RATINGS_BACKUP_MOUNT)/idxbackup/hakuneko/_dbBackup
READING_HISTORY_BACKUP ?= $(RATINGS_BACKUP_ROOT)/hakuneko-reading-history-$(shell date +%Y%m%d-%H%M%S).sqlite
RATINGS_BACKUP ?= $(RATINGS_BACKUP_ROOT)/hakuneko-rating-library-$(shell date +%Y%m%d-%H%M%S).sqlite
.PHONY: test-backup-path
test-backup-path:
	sh -n ./scripts/title-storage-migration.sh
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./internal/backuppath ./cmd/manga-ratings ./cmd/backfill-reading-history ./cmd/backfill-page-counts ./cmd/refresh-nhentai-metadata

.PHONY: check-rating-backup-path check-reading-history-backup-path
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

.PHONY: test-reading-history backfill-reading-history-plan backfill-reading-history-apply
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

.PHONY: test-title-storage-migration
test-title-storage-migration:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./cmd/migrate-title-storage

.PHONY: test-canonical-title-storage
test-canonical-title-storage:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain ./model ./presentation -run '^(TestSameCanonicalChapterTitleRequiresCompatibleVariants|TestNormalizeLibraryTitleUsesUnicodeCaseFoldAndWhitespace|TestCanonicalTitleIndexGroupsExactNormalizedTitlesWithoutMergingSourceState|TestCanonicalTitlePrimaryUsesLatestKnownChapterAndKeepsAlternates|TestCanonicalTitlePrimaryOrdersCrossLabelEpisodeNumber|TestCompareChapterTitlesOrdersEpisodeAndChapterNumbers|TestCanonicalTitlePromotesRemainingSourceWhenPrimaryIsRemoved|TestBookmarkViewGroupsExactTitlesAndKeepsEverySourceSelectable|TestCanonicalBookmarkSourcesExposePerSourceDownloadUsage|TestCanonicalBookmarkRollupDeduplicatesIdenticalMangaDexUUIDAliases|TestBookmarkSearchMatchesDeduplicatedMangaDexUUIDAlias|TestBookmarkRollupMergesCrossConnectorChapterVariants|TestBookmarkChapterSetKeepsLanguagesAndAmbiguousVolumesSeparate)$$'

.PHONY: test-download-usage-cache
test-download-usage-cache:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./presentation -run '^TestDownloadUsageRefreshesAfterExternalArchiveImport$$' -count=1

.PHONY: test-link-canonical-source
test-link-canonical-source:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./model ./presentation -run '^(TestLinkCanonicalTitleSourcePreservesBookmarkAndTargetStorage|TestLinkCanonicalTitleSourcePreservesDownloadedAndReadData|TestLinkCanonicalTitleSourceRefusesInProgressDownload|TestLinkCanonicalTitleSourceRoute)$$'

.PHONY: test-canonical-chapter-coverage
test-canonical-chapter-coverage:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^(TestScannerSkipsChaptersCoveredByLinkedSource|TestSameCanonicalChapterTitleRequiresCompatibleVariants)$$'

.PHONY: title-storage-check
title-storage-check:
	sh -n ./scripts/title-storage-migration.sh

.PHONY: detach-bookmarks-plan detach-bookmarks-apply
BOOKMARK_DETACH_INPUT ?=
BOOKMARK_DETACH_PLAN ?=
detach-bookmarks-plan:
	node ./scripts/detach-bookmarks.mjs plan "$(BOOKMARK_DETACH_INPUT)" "$(BOOKMARK_DETACH_PLAN)"

detach-bookmarks-apply:
	node ./scripts/detach-bookmarks.mjs apply "$(BOOKMARK_DETACH_PLAN)"

.PHONY: plan-bookmark-links
LINK_FILE ?=
LINK_PLAN ?=
plan-bookmark-links:
	go run ./cmd/import-bookmarks -file "$(LINK_FILE)" -plan "$(LINK_PLAN)"

.PHONY: remote-status
remote-status:
	sh ./scripts/remote-status.sh

.PHONY: release-plan release-stage release-review release-review-build release-review-core release-review-storage release-review-ui release-review-connectors release-commit release-push
release-plan:
	sh ./scripts/release-modern.sh plan
release-stage:
	sh ./scripts/release-modern.sh stage
release-review:
	sh ./scripts/release-modern.sh review
release-review-build:
	sh ./scripts/release-modern.sh review-build
release-review-core:
	sh ./scripts/release-modern.sh review-core
release-review-storage:
	sh ./scripts/release-modern.sh review-storage
release-review-ui:
	sh ./scripts/release-modern.sh review-ui
release-review-connectors:
	sh ./scripts/release-modern.sh review-connectors
release-commit:
	sh ./scripts/release-modern.sh commit
release-push:
	sh ./scripts/release-modern.sh push
verify-readme:
	node ./scripts/verify-readme-assets.mjs

# Bookmark metadata repair: plan and apply connector-scoped tag-only refreshes separately.
.PHONY: bookmark-tags-plan bookmark-tags-apply bookmark-tags-verify
BOOKMARK_TAG_CONNECTOR ?= mangaread
BOOKMARK_TAG_MANGA_ID ?=
BOOKMARK_TAG_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
BOOKMARK_TAG_PLAN ?= $(HOME)/.local/state/codex/hakuneko/$(BOOKMARK_TAG_CONNECTOR)-bookmark-tags-plan.json
BOOKMARK_TAG_REPORT ?= $(HOME)/.local/state/codex/hakuneko/$(BOOKMARK_TAG_CONNECTOR)-bookmark-tags-report.json
BOOKMARK_TAG_DELAY_MS ?= 900
bookmark-tags-plan:
	test -n "$(BOOKMARK_TAG_CONNECTOR)"
	go run ./cmd/refresh-bookmark-tags --mode plan --connector "$(BOOKMARK_TAG_CONNECTOR)" --manga-id "$(BOOKMARK_TAG_MANGA_ID)" --database "$(BOOKMARK_TAG_DATABASE)" --plan "$(BOOKMARK_TAG_PLAN)"

bookmark-tags-apply:
	test -s "$(BOOKMARK_TAG_PLAN)"
	go run ./cmd/refresh-bookmark-tags --mode apply --connector "$(BOOKMARK_TAG_CONNECTOR)" --database "$(BOOKMARK_TAG_DATABASE)" --plan "$(BOOKMARK_TAG_PLAN)" --report "$(BOOKMARK_TAG_REPORT)" --delay-ms "$(BOOKMARK_TAG_DELAY_MS)"

bookmark-tags-verify:
	test -s "$(BOOKMARK_TAG_PLAN)"
	test -s "$(BOOKMARK_TAG_REPORT)"
	go run ./cmd/refresh-bookmark-tags --mode verify --connector "$(BOOKMARK_TAG_CONNECTOR)" --database "$(BOOKMARK_TAG_DATABASE)" --plan "$(BOOKMARK_TAG_PLAN)" --report "$(BOOKMARK_TAG_REPORT)"

.PHONY: bookmark-title-correction-plan bookmark-title-correction-apply
BOOKMARK_TITLE_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
BOOKMARK_TITLE_CONNECTOR ?=
BOOKMARK_TITLE_MANGA_ID ?=
BOOKMARK_TITLE_EXPECTED ?=
BOOKMARK_TITLE_NEW ?=
bookmark-title-correction-plan:
	test -n "$(BOOKMARK_TITLE_CONNECTOR)" -a -n "$(BOOKMARK_TITLE_MANGA_ID)" -a -n "$(BOOKMARK_TITLE_EXPECTED)" -a -n "$(BOOKMARK_TITLE_NEW)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/update-bookmark-title --database "$(BOOKMARK_TITLE_DATABASE)" --connector "$(BOOKMARK_TITLE_CONNECTOR)" --manga-id "$(BOOKMARK_TITLE_MANGA_ID)" --expected-title "$(BOOKMARK_TITLE_EXPECTED)" --title "$(BOOKMARK_TITLE_NEW)"

bookmark-title-correction-apply:
	test -n "$(BOOKMARK_TITLE_CONNECTOR)" -a -n "$(BOOKMARK_TITLE_MANGA_ID)" -a -n "$(BOOKMARK_TITLE_EXPECTED)" -a -n "$(BOOKMARK_TITLE_NEW)"
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go run ./cmd/update-bookmark-title --database "$(BOOKMARK_TITLE_DATABASE)" --connector "$(BOOKMARK_TITLE_CONNECTOR)" --manga-id "$(BOOKMARK_TITLE_MANGA_ID)" --expected-title "$(BOOKMARK_TITLE_EXPECTED)" --title "$(BOOKMARK_TITLE_NEW)" --apply

.PHONY: mangakatana-tags-plan mangakatana-tags-apply mangakatana-tags-verify
MANGAKATANA_TAG_DATABASE ?= $(HOME)/.local/share/hakuneko-go/library.sqlite
MANGAKATANA_TAG_PLAN ?= $(HOME)/.local/state/codex/hakuneko/mangakatana-tags-plan-20261214.json
MANGAKATANA_TAG_REPORT ?= $(HOME)/.local/state/codex/hakuneko/mangakatana-tags-report-20261214.json
MANGAKATANA_TAG_DELAY_MS ?= 900
mangakatana-tags-plan:
	go run ./cmd/refresh-bookmark-tags --mode plan --connector mangakatana --database "$(MANGAKATANA_TAG_DATABASE)" --plan "$(MANGAKATANA_TAG_PLAN)"

mangakatana-tags-apply:
	test -s "$(MANGAKATANA_TAG_PLAN)"
	go run ./cmd/refresh-bookmark-tags --mode apply --connector mangakatana --database "$(MANGAKATANA_TAG_DATABASE)" --plan "$(MANGAKATANA_TAG_PLAN)" --report "$(MANGAKATANA_TAG_REPORT)" --delay-ms "$(MANGAKATANA_TAG_DELAY_MS)"

mangakatana-tags-verify:
	test -s "$(MANGAKATANA_TAG_PLAN)"
	test -s "$(MANGAKATANA_TAG_REPORT)"
	go run ./cmd/refresh-bookmark-tags --mode verify --connector mangakatana --database "$(MANGAKATANA_TAG_DATABASE)" --plan "$(MANGAKATANA_TAG_PLAN)" --report "$(MANGAKATANA_TAG_REPORT)"
