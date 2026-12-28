.PHONY: test test-reader test-ocecomic test-asurascans test-mangak test-mangafire test-comicextra test-ysk-comics test-xoxocomic test-comizy test-cover test-manga-chapter-cache test-existing-download-importer test-sqlite-write-lock test-faulty-connectors test-bookmark-rollup test-bookmark-sorting test-bookmark-title-update test-catalog test-source-url-canonicalization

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
