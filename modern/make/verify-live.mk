.PHONY: verify-live-reader-toolbar verify-running-pages verify-http-logs
HAKUNEKO_BOOKMARK_QUERY ?=
HAKUNEKO_BOOKMARK_EXPECT_TITLE ?=
HAKUNEKO_BOOKMARK_EXPECT_CONNECTORS ?=

verify-http-logs:
	sh ./scripts/verify-http-logs.sh

verify-running-pages:
	HAKUNEKO_READER_URL="$(HAKUNEKO_READER_URL)" \
	HAKUNEKO_BOOKMARK_QUERY="$(HAKUNEKO_BOOKMARK_QUERY)" \
	HAKUNEKO_BOOKMARK_EXPECT_TITLE="$(HAKUNEKO_BOOKMARK_EXPECT_TITLE)" \
	HAKUNEKO_BOOKMARK_EXPECT_CONNECTORS="$(HAKUNEKO_BOOKMARK_EXPECT_CONNECTORS)" \
	node ./scripts/verify-running-pages.mjs

verify-live-reader-toolbar:
	node ./scripts/verify-live-reader-toolbar.mjs
