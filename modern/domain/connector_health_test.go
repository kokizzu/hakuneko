package domain

import (
	"context"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
)

type connectorHealthFixture struct {
	failFor map[string]error
	pageURL string
	calls   int
}

func (*connectorHealthFixture) ID() string { return "fixture" }

func (c *connectorHealthFixture) ListChapters(_ context.Context, _ *http.Client, bookmark model.Bookmark) ([]Chapter, error) {
	c.calls++
	if err := c.failFor[bookmark.MangaID]; err != nil {
		return nil, err
	}
	return []Chapter{{ID: "chapter-1", Title: "Chapter 1", Language: "en"}}, nil
}

func (c *connectorHealthFixture) ListPages(context.Context, *http.Client, Chapter) ([]Page, error) {
	if c.pageURL == "" {
		return nil, nil
	}
	return []Page{{URL: c.pageURL}}, nil
}

func TestListMangaChaptersRecordsSuccessfulConnectorCheck(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Manga Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	connector := &connectorHealthFixture{failFor: map[string]error{}}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors = map[string]Connector{"fixture": connector}
	bookmark, err := store.GetBookmark(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if chapters, err := scanner.ListMangaChapters(ctx, bookmark); err != nil || len(chapters) != 1 {
		t.Fatalf("ListMangaChapters() = %d chapters, %v; want one chapter", len(chapters), err)
	}
	outcomes, err := store.ConnectorOutcomes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Connector != "fixture" || outcomes[0].Outcome != "ok" || outcomes[0].Count != 1 {
		t.Fatalf("connector outcomes = %+v, want one successful chapter-list check", outcomes)
	}
}

func TestManualMangaChapterDownloadCreatesReadableCBZAndSkipsDuplicates(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Manga Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	pageHits := 0
	page := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pageHits++
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(page)
	}))
	defer server.Close()
	connector := &connectorHealthFixture{failFor: map[string]error{}, pageURL: server.URL}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors = map[string]Connector{"fixture": connector}
	bookmark, err := store.GetBookmark(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	first, err := scanner.DownloadMangaChapter(ctx, bookmark, "chapter-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Path); err != nil {
		t.Fatalf("downloaded CBZ missing at %q: %v", first.Path, err)
	}
	second, err := scanner.DownloadMangaChapter(ctx, bookmark, "chapter-1")
	if err != nil {
		t.Fatal(err)
	}
	if second.Path != first.Path || pageHits != 1 {
		t.Fatalf("repeat download = %+v, page requests=%d; want same archive and no redownload", second, pageHits)
	}
}

func TestScannerCoolsDownConnectorOnlyWhenEveryBookmarkProbeFails(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[
		{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}},
		{"title":{"connector":"Fixture","manga":"Beta"},"key":{"connector":"fixture","manga":"beta"}}
	]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	pageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fixture-page"))
	}))
	defer pageServer.Close()
	connector := &connectorHealthFixture{pageURL: pageServer.URL, failFor: map[string]error{
		"alpha": errors.New("no such host"),
		"beta":  errors.New("no such host"),
	}}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.SetConnectorRetryDelay(3 * time.Hour)
	scanner.SetRateLimitSkipDelay(0)
	scanner.connectors = map[string]Connector{"fixture": connector}

	if err := scanner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Errors != 2 || status.Deferred != 0 || connector.calls != 2 {
		t.Fatalf("all-failed scan status=%+v connectorCalls=%d", status, connector.calls)
	}
	cooldowns, err := store.ActiveConnectorCooldowns(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cooldowns["fixture"]; !ok {
		t.Fatalf("all-failed connector has no active cooldown: %v", cooldowns)
	}
	outcomes, err := store.ConnectorOutcomes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Outcome != "error" || outcomes[0].Category != "no such host" || outcomes[0].Count != 2 {
		t.Fatalf("connector outcomes = %+v, want no-such-host x2", outcomes)
	}

	if err := scanner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	status, err = store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Deferred != 2 || status.Errors != 0 || connector.calls != 2 {
		t.Fatalf("cooldown scan status=%+v connectorCalls=%d, want two deferred and no new probes", status, connector.calls)
	}

	if err := store.SetConnectorCooldown(ctx, "fixture", time.Now().UTC().Add(-time.Hour), "no such host"); err != nil {
		t.Fatal(err)
	}
	delete(connector.failFor, "alpha")
	if err := scanner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	status, err = store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Deferred != 0 || status.Errors != 1 || connector.calls != 4 {
		t.Fatalf("mixed-result scan status=%+v connectorCalls=%d", status, connector.calls)
	}
	cooldowns, err = store.ActiveConnectorCooldowns(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cooldowns["fixture"]; ok {
		t.Fatalf("connector with a successful manga probe was cooled down: %v", cooldowns)
	}
}

func TestConnectorErrorCategoryNormalizesCommonFailures(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "request failed with status 404", want: "HTTP status 404"},
		{input: "HTTP/1.1 502 Bad Gateway", want: "HTTP status 502"},
		{input: "list pages for Chapter 100: MangaHere did not return image URL for page 1", want: "page image URL missing"},
		{input: "list pages for Chapter 404: MangaHere did not return image URL for page 1", want: "page image URL missing"},
		{input: "decode response: unexpected token", want: "decode response error"},
		{input: "tls: failed to verify: x509: certificate signed by unknown authority", want: "tls: certificate signed by unknown authority"},
		{input: "Get https://example.test: no such host", want: "no such host"},
		{input: "source returned no chapters", want: "returned no chapters"},
		{input: "no page images found for ch.123", want: "no page images found"},
		{input: "no page images found for Chapter 456", want: "no page images found"},
	}
	for _, test := range tests {
		if got := connectorErrorCategory(errors.New(test.input)); got != test.want {
			t.Errorf("connectorErrorCategory(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}
