.PHONY: test-manga-ad-filter test-manga-ad-inventory test-manga-ad-inventory-race test-manga-ad-cleanup test-manga-ad-cleanup-stop test-manga-ad-catalog

test-manga-ad-filter:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test ./domain ./model ./presentation -run '^(TestWriteCBZWithAdFilterSkipsExactConfirmedImageAndCountsRetainedPages|TestWriteCBZWithAdFilterDoesNotInstallArchiveWhenRestoreRecordFails|TestScannerSkipsConfirmedAdPageUpdatesCountsCoverAndRestoreManifest|TestFetchMangaCoverImageSkipsConfirmedAdvertisementPage|TestDownloadedAdPageInvalidatesCachedMangaCover)$$'

test-manga-ad-inventory:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/manga-ad-inventory

test-manga-ad-inventory-race:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -race -count=1 ./cmd/manga-ad-inventory

test-manga-ad-cleanup:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/manga-ad-cleanup
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./domain -run '^TestAppendAdImageRestoreRecordsRebasesEarlierPendingRemoval$$'

test-manga-ad-cleanup-stop:
	node --test ./scripts/stop-manga-ad-cleanup.test.mjs

test-manga-ad-catalog:
	GOCACHE="$${GOCACHE:-/tmp/hakuneko-modern-go-cache}" go test -count=1 ./cmd/manga-ad-catalog
