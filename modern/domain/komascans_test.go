package domain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestKomaScansPagesPreferImageSrcOverSrcset(t *testing.T) {
	const pageURL = "https://media.komascans.com/chapters/chapter-105/page-1.webp"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chapter-105" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<figure class="reader-media-page"><picture><source type="image/avif" srcset="https://media.komascans.com/reader-variants/hash/800.avif 800w"><img src="`+pageURL+`" srcset="https://media.komascans.com/reader-variants/hash/1200.webp 1200w" alt="Page 1"></picture></figure>`)
	}))
	defer server.Close()

	pages, err := komaScansPages(context.Background(), server.Client(), server.URL+"/chapter-105")
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != pageURL {
		t.Fatalf("pages = %+v, want the concrete image src %q rather than a srcset candidate", pages, pageURL)
	}
}
