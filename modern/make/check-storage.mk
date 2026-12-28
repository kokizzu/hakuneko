.PHONY: test-title-storage-migration test-canonical-title-storage test-download-usage-cache test-link-canonical-source test-canonical-chapter-coverage title-storage-check

test-title-storage-migration:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./cmd/migrate-title-storage

test-canonical-title-storage:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain ./model ./presentation -run '^(TestSameCanonicalChapterTitleRequiresCompatibleVariants|TestNormalizeLibraryTitleUsesUnicodeCaseFoldAndWhitespace|TestCanonicalTitleIndexGroupsExactNormalizedTitlesWithoutMergingSourceState|TestCanonicalTitlePrimaryUsesLatestKnownChapterAndKeepsAlternates|TestCanonicalTitlePrimaryOrdersCrossLabelEpisodeNumber|TestCompareChapterTitlesOrdersEpisodeAndChapterNumbers|TestCanonicalTitlePromotesRemainingSourceWhenPrimaryIsRemoved|TestBookmarkViewGroupsExactTitlesAndKeepsEverySourceSelectable|TestCanonicalBookmarkSourcesExposePerSourceDownloadUsage|TestCanonicalBookmarkRollupDeduplicatesIdenticalMangaDexUUIDAliases|TestBookmarkSearchMatchesDeduplicatedMangaDexUUIDAlias|TestBookmarkRollupMergesCrossConnectorChapterVariants|TestBookmarkChapterSetKeepsLanguagesAndAmbiguousVolumesSeparate)$$'

test-download-usage-cache:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./presentation -run '^TestDownloadUsageRefreshesAfterExternalArchiveImport$$' -count=1

test-link-canonical-source:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./model ./presentation -run '^(TestLinkCanonicalTitleSourcePreservesBookmarkAndTargetStorage|TestLinkCanonicalTitleSourcePreservesDownloadedAndReadData|TestLinkCanonicalTitleSourceRefusesInProgressDownload|TestLinkCanonicalTitleSourceRoute)$$'

test-canonical-chapter-coverage:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain -run '^(TestScannerSkipsChaptersCoveredByLinkedSource|TestSameCanonicalChapterTitleRequiresCompatibleVariants)$$'

title-storage-check:
	sh -n ./scripts/title-storage-migration.sh
