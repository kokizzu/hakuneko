.DEFAULT_GOAL := help

include make/build.mk
include make/deps.mk
include make/run.mk
include make/check.mk
include make/verify-live.mk
include make/launcher.mk
include make/publish.mk
include make/publish-isolated.mk

.PHONY: help
help:
	@printf '%s\n' 'HakuNeko Go + Svelte MPA' '  make build              build frontend and backend' '  make web                build and run the local application' '  make web-restart        rebuild and restart the local application' '  make web-check          build and run without starting an automatic scan' '  make user-service-plan  preview the user systemd unit and paths' '  make user-service-check validate the script and preview configured paths' '  make user-service-install build, install to ~/go/bin, enable and start the user service' '  make user-service-install-backend build/install only Go backend and restart existing service' '  make user-service-verify verify the installed unit, binary, and live database path' '  make test               run Go and frontend tests' '  make test-cover         run focused cover, cache, and chapter-order regressions' '  make verify-http        smoke-test the current binary with an isolated DB' '  make verify-running-http check an already-running local app' '  make verify-sources     check bookmark source chapter/image parsing' '  make inspect-cbz ARCHIVE=... [ENTRY=...] [PATTERN=...] inspect archive entries' '  make repair-cbz-plan REPAIR_PLAN=... DOWNLOAD_ROOT=... review exact source/target hashes and image counts' '  make repair-cbz-apply REPAIR_PLAN=... DOWNLOAD_ROOT=... REPAIR_BACKUP_DIR=... apply reviewed archive replacements' '  make launcher-check     check launcher scripts and build assets' '  make launcher-plan      preview the reversible desktop launcher switch' '  make launcher-apply     replace the system HakuNeko launcher with Go' '  make launcher-rollback  restore the original desktop launcher' '  make publish-stage      stage only the modern Go + Svelte app' '  make publish-review     review staged paths and whitespace' '  make publish-commit     commit only the staged modern app'
	@printf '%s\n' '  make clean-go-cache     remove the configured Go build cache' '  make clean-go-cache-dir-plan GO_CACHE_DIR=/tmp/... review an unused marker-only Go cache directory' '  make clean-go-cache-dir-apply GO_CACHE_DIR=/tmp/... remove the reviewed marker-only Go cache directory'
	@printf '%s\n' '  make test-faulty-connectors run faulty-source alternate matching regression tests'
	@printf '%s\n' '  make test-reader run focused downloaded-reader regressions'
	@printf '%s\n' '  make test-existing-download-importer run the canonical archive importer regression'
	@printf '%s\n' '  make user-service-stage  build and install ~/go/bin binary and user unit without restarting' '  make publish-stage-isolated  stage the modern app without unrelated index changes' '  make publish-review-isolated review the isolated staged paths' '  make publish-commit-isolated commit only the isolated modern app paths'
	@printf '%s\n' '  make backfill-page-counts preview downloaded archive page counts' '  make backfill-page-counts-apply count and persist missing chapter page totals'
	@printf '%s\n' '  make test-reading-history run legacy reading-progress backfill regressions' '  make backfill-reading-history-plan compare old recent-read markers with current progress' '  make backfill-reading-history-apply snapshot the library and apply the reviewed plan'
	@printf '%s\n' '  make verify-browser     test the main UI flows with headless Chrome/Firefox' '  make verify-running-pages check all pages on the running local app in headless Chrome' '  make verify-running-reader verify nHentai reader pages and saved progress' '  make verify-live-reader-toolbar check the compact two-row reader toolbar in a browser'
	@printf '%s\n' '  make plan-bookmark-links LINK_FILE=... LINK_PLAN=/tmp/... classify HTML/Telegram exports by host before importing'
	@printf '%s\n' '  make backup-rating-library RATINGS_BACKUP=... snapshot and integrity-check the live SQLite database' '  make import-manga-ratings RATINGS_BACKUP=... RATINGS_CSV=... import only verified rating rows after deployment'
	@printf '%s\n' '  make bookmark-tags-plan BOOKMARK_TAG_CONNECTOR=... [BOOKMARK_TAG_MANGA_ID=...] preview a connector or one exact title' '  make bookmark-tags-apply BOOKMARK_TAG_CONNECTOR=... refresh only planned bookmark tags' '  make bookmark-tags-verify BOOKMARK_TAG_CONNECTOR=... verify the refreshed tags'
	@printf '%s\n' '  make title-storage-plan TITLE_STORAGE_DOWNLOAD_ROOT=... create a durable archive relocation plan' '  make title-storage-report TITLE_STORAGE_DOWNLOAD_ROOT=... review counts, blocked paths, and samples' '  make title-storage-apply TITLE_STORAGE_DOWNLOAD_ROOT=... TITLE_STORAGE_BACKUP=... backup, migrate, verify, and restart' '  make title-storage-verify TITLE_STORAGE_DOWNLOAD_ROOT=... verify the canonical title archive layout' '  make title-storage-rollback TITLE_STORAGE_DOWNLOAD_ROOT=... TITLE_STORAGE_BACKUP=... restore planned original paths'
	@printf '%s\n' '  make detach-bookmarks-plan BOOKMARK_DETACH_INPUT=... BOOKMARK_DETACH_PLAN=... preview bookmark removal while preserving reviewed files and reading history' '  make detach-bookmarks-apply BOOKMARK_DETACH_PLAN=... apply the reviewed detach plan'
	@printf '%s\n' '  make retry-failed-plan   preview a bounded connector/error retry plan' '  make retry-failed-apply  apply the reviewed retry plan from /tmp'
	@printf '%s\n' '  make faulty-connectors-plan FAULTY_CONNECTOR_PLAN=/tmp/... preview empty duplicates from all-error connectors' '  make faulty-connectors-apply FAULTY_CONNECTOR_PLAN=/tmp/... remove only reviewed, still-empty duplicates'
