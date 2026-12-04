.PHONY: web web-check inspect-library

web:
	sh ./scripts/run-web.sh

web-check:
	HAKUNEKO_AUTO_SCAN=false HAKUNEKO_ADDR=127.0.0.1:41877 sh ./scripts/run-web.sh

inspect-library:
	sh ./scripts/inspect-library.sh
