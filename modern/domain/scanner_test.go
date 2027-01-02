package domain

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kokizzu/hakuneko-modern/model"
)

type fixtureConnector struct {
	pageURL  string
	chapters *[]Chapter
}

type adFixtureConnector struct {
	chapters []Chapter
	pages    []Page
}

func (adFixtureConnector) ID() string { return "fixture" }

func (c adFixtureConnector) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	return append([]Chapter(nil), c.chapters...), nil
}

func (c adFixtureConnector) ListPages(context.Context, *http.Client, Chapter) ([]Page, error) {
	return append([]Page(nil), c.pages...), nil
}

type rateLimitFixtureConnector struct {
	calls int
}

type countingNHentaiConnector struct {
	calls int
}

func (*countingNHentaiConnector) ID() string { return "nhentai" }

func (c *countingNHentaiConnector) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	c.calls++
	return []Chapter{{ID: "12345", Title: "Oneshot", Language: "en"}}, nil
}

func (*countingNHentaiConnector) ListPages(context.Context, *http.Client, Chapter) ([]Page, error) {
	return nil, nil
}

type parallelQueueFixtureConnector struct {
	id       string
	imageURL string
	started  chan<- string
	release  <-chan struct{}
}

func TestChapterArchiveFilenameTruncatesLongTitlesWithoutCollisions(t *testing.T) {
	longTitle := "Vol.12 Ch.0049 Sindrom Refeeding (id) [17a80ef5-b4f1-4db3-96bf-50f5c3c41911, 2ca8ffef-5401-40f2-acca-88ec09338973, 65f5cfb2-4809-42a5-941b-b16ec1b01416, 6e8f0800-5c10-4be1-b949-53b4edc93e24, 70dbd7c8-c70c-4ef0-a49d-96025f2e4ba7, 719f9844-0471-4f66-800a-6dfd5501cd05]"
	if len(longTitle)+len(".cbz") <= 255 {
		t.Fatalf("fixture title is %d bytes; want to reproduce a filesystem component over 255 bytes", len(longTitle)+len(".cbz"))
	}

	filename, err := chapterArchiveFilename(longTitle, ".cbz")
	if err != nil {
		t.Fatalf("chapterArchiveFilename() error = %v", err)
	}
	if len(filename) > maxChapterArchiveFilenameBytes {
		t.Fatalf("filename is %d bytes, want at most %d", len(filename), maxChapterArchiveFilenameBytes)
	}
	if filepath.Ext(filename) != ".cbz" {
		t.Fatalf("filename extension = %q, want .cbz", filepath.Ext(filename))
	}
	if !strings.HasPrefix(filename, "Vol.12 Ch.0049 Sindrom Refeeding (id)") {
		t.Fatalf("filename lost its readable title prefix: %q", filename)
	}
	if !utf8.ValidString(filename) {
		t.Fatalf("filename is not valid UTF-8: %q", filename)
	}
	if repeated, err := chapterArchiveFilename(longTitle, ".cbz"); err != nil || repeated != filename {
		t.Fatalf("filename is not stable: %q, %v; first was %q", repeated, err, filename)
	}
	otherTitle := strings.Replace(longTitle, "Sindrom Refeeding", "Sindrom Refeeding Extra", 1)
	other, err := chapterArchiveFilename(otherTitle, ".cbz")
	if err != nil || other == filename {
		t.Fatalf("different long titles collide: %q, %v", other, err)
	}
	unicodeFilename, err := chapterArchiveFilename(strings.Repeat("章", 100), ".cbz")
	if err != nil || !utf8.ValidString(unicodeFilename) || len(unicodeFilename) > maxChapterArchiveFilenameBytes {
		t.Fatalf("Unicode filename = %q, %v; want valid UTF-8 within %d bytes", unicodeFilename, err, maxChapterArchiveFilenameBytes)
	}
	short, err := chapterArchiveFilename("Chapter 1", ".cbz")
	if err != nil || short != "Chapter 1.cbz" {
		t.Fatalf("short filename = %q, %v; want original title plus extension", short, err)
	}
}

func TestScannerDownloadsChapterWithLongTitleUsingBoundedFilename(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "long-chapter-title", Title: "Koudo ni Hattatsu Shita Igaku wa Mahou to Kubetsu ga Tsukanai"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	chapter := Chapter{
		ID:       "953511f3-4a4c-4369-95dd-76997bc9fa1f",
		Title:    "Vol.12 Ch.0049 Sindrom Refeeding (id) [17a80ef5-b4f1-4db3-96bf-50f5c3c41911, 2ca8ffef-5401-40f2-acca-88ec09338973, 65f5cfb2-4809-42a5-941b-b16ec1b01416, 6e8f0800-5c10-4be1-b949-53b4edc93e24, 70dbd7c8-c70c-4ef0-a49d-96025f2e4ba7, 719f9844-0471-4f66-800a-6dfd5501cd05]",
		Language: "id",
	}
	pageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fixture page"))
	}))
	defer pageServer.Close()

	downloadDir := filepath.Join(root, "downloads")
	scanner := NewScanner(store, downloadDir, false, ".cbz")
	connector := fixtureConnector{pageURL: pageServer.URL}
	titleKey := ChapterTitleKey(chapter.Title, chapter.Language)
	if err := scanner.downloadChapter(ctx, connector, bookmark, chapter, titleKey); err != nil {
		t.Fatalf("downloadChapter() = %v; want the long title archived successfully", err)
	}

	canonical, err := store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	directory := CanonicalTitleSourceDirectory(downloadDir, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, chapter.Language)
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("archive directory has %d entries, want one: %+v", len(entries), entries)
	}
	if len(entries[0].Name()) > maxChapterArchiveFilenameBytes {
		t.Fatalf("archive filename is %d bytes, want at most %d", len(entries[0].Name()), maxChapterArchiveFilenameBytes)
	}
	archivePath := filepath.Join(directory, entries[0].Name())
	if pageCount, err := CountCBZPages(archivePath); err != nil || pageCount != 1 {
		t.Fatalf("CountCBZPages() = %d, %v; want one archived page", pageCount, err)
	}
	downloaded, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
	if err != nil || downloaded.Path != archivePath || downloaded.PageCount != 1 {
		t.Fatalf("downloaded chapter = %+v, %v; want the bounded archive path with one page", downloaded, err)
	}
}

func (c parallelQueueFixtureConnector) ID() string { return c.id }

func (parallelQueueFixtureConnector) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	return nil, nil
}

func (c parallelQueueFixtureConnector) ListPages(ctx context.Context, _ *http.Client, _ Chapter) ([]Page, error) {
	c.started <- c.id
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.release:
		return []Page{{URL: c.imageURL}}, nil
	}
}

func (*rateLimitFixtureConnector) ID() string { return "fixture" }

func (c *rateLimitFixtureConnector) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	c.calls++
	return []Chapter{{ID: "chapter-1", Title: "Chapter 1", Language: "en"}}, nil
}

func (*rateLimitFixtureConnector) ListPages(context.Context, *http.Client, Chapter) ([]Page, error) {
	return nil, nil
}

func (fixtureConnector) ID() string { return "fixture" }

func (c fixtureConnector) ListChapters(context.Context, *http.Client, model.Bookmark) ([]Chapter, error) {
	if c.chapters != nil {
		return append([]Chapter(nil), (*c.chapters)...), nil
	}
	return []Chapter{
		{ID: "en-1", Title: "Chapter 1 (en)", Language: "english"},
		{ID: "id-1", Title: "Chapter 1 (id)", Language: "id"},
		{ID: "ja-1", Title: "Chapter 1 (ja)", Language: "ja"},
	}, nil
}

func (c fixtureConnector) ListPages(context.Context, *http.Client, Chapter) ([]Page, error) {
	return []Page{{URL: c.pageURL}}, nil
}

func TestWriteCBZRejectsHTMLAndEmptyPageResponses(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
	}{
		{name: "HTML error page", contentType: "text/html; charset=utf-8", body: "<!doctype html><html><body>404 Not Found</body></html>"},
		{name: "HTML body mislabeled as octet stream", contentType: "application/octet-stream", body: "<!doctype html><html><body>Image unavailable</body></html>"},
		{name: "empty body", contentType: "application/octet-stream", body: ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", testCase.contentType)
				_, _ = fmt.Fprint(w, testCase.body)
			}))
			defer server.Close()

			destination := filepath.Join(t.TempDir(), "chapter.cbz")
			err := writeCBZ(context.Background(), server.Client(), destination, []Page{{URL: server.URL}})
			if err == nil {
				t.Fatal("writeCBZ accepted a non-image page response")
			}
			if _, statErr := os.Stat(destination); !os.IsNotExist(statErr) {
				t.Fatalf("invalid archive remains at %s (stat error: %v)", destination, statErr)
			}
		})
	}
}

func TestWriteCBZReportsCompletedPageProgress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("page"))
	}))
	defer server.Close()

	destination := filepath.Join(t.TempDir(), "chapter.cbz")
	var progress [][2]int
	err := writeCBZ(context.Background(), server.Client(), destination, []Page{
		{URL: server.URL + "/1.jpg"},
		{URL: server.URL + "/2.jpg"},
	}, func(done, total int) {
		progress = append(progress, [2]int{done, total})
	})
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]int{{1, 2}, {2, 2}}
	if len(progress) != len(want) {
		t.Fatalf("page progress = %v, want %v", progress, want)
	}
	for i := range want {
		if progress[i] != want[i] {
			t.Fatalf("page progress = %v, want %v", progress, want)
		}
	}
}

func TestWriteCBZWithAdFilterSkipsExactConfirmedImageAndCountsRetainedPages(t *testing.T) {
	adImage := encodePNG(t, advertisementFixture(1000, 563))
	ordinaryImage := []byte("ordinary comic page")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Path == "/ad.png" {
			_, _ = w.Write(adImage)
			return
		}
		_, _ = w.Write(ordinaryImage)
	}))
	defer server.Close()

	confirmedAd, err := ComputeImageSignature(adImage)
	if err != nil {
		t.Fatal(err)
	}
	confirmedAd.Classification = "confirmed-ad"
	destination := filepath.Join(t.TempDir(), "chapter.cbz")
	pages := []Page{{URL: server.URL + "/ad.png"}, {URL: server.URL + "/page.png"}}
	result, err := writeCBZWithAdFilter(context.Background(), server.Client(), destination, pages, []model.AdImageSignature{confirmedAd})
	if err != nil {
		t.Fatalf("writeCBZWithAdFilter() error = %v", err)
	}
	if result.PageCount != 1 || len(result.RemovedAds) != 1 {
		t.Fatalf("archive result = %+v; want one retained page and one removed confirmed ad", result)
	}
	if result.RemovedAds[0].EntryIndex != 0 || result.RemovedAds[0].ImageSHA256 != confirmedAd.SHA256 {
		t.Fatalf("removed ad record = %+v; want original page 1 and its confirmed SHA-256", result.RemovedAds[0])
	}
	archive, err := zip.OpenReader(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if len(archive.File) != 1 {
		t.Fatalf("archive has %d entries, want only the non-ad page", len(archive.File))
	}
	page, err := archive.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	got, err := io.ReadAll(page)
	if err != nil || !bytes.Equal(got, ordinaryImage) {
		t.Fatalf("remaining archive page = %q, %v; want %q", got, err, ordinaryImage)
	}
}

func TestWriteCBZWithAdFilterDoesNotInstallArchiveWhenRestoreRecordFails(t *testing.T) {
	adImage := encodePNG(t, advertisementFixture(1000, 563))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Path == "/ad.png" {
			_, _ = w.Write(adImage)
			return
		}
		_, _ = w.Write([]byte("ordinary page"))
	}))
	defer server.Close()
	signature, err := ComputeImageSignature(adImage)
	if err != nil {
		t.Fatal(err)
	}
	signature.Classification = "confirmed-ad"
	destination := filepath.Join(t.TempDir(), "chapter.cbz")
	_, err = writeCBZWithAdFilterBeforeInstall(context.Background(), server.Client(), destination, []Page{{URL: server.URL + "/ad.png"}, {URL: server.URL + "/page.png"}}, []model.AdImageSignature{signature}, func(string, []model.AdImageRemovedPage) error {
		return errors.New("restore manifest unavailable")
	})
	if err == nil || !strings.Contains(err.Error(), "restore manifest unavailable") {
		t.Fatalf("writeCBZWithAdFilterBeforeInstall() error = %v; want restore-record failure", err)
	}
	if _, statErr := os.Stat(destination); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("archive stat error = %v; want no installed archive without a restore record", statErr)
	}
}

func TestScannerSkipsConfirmedAdPageUpdatesCountsCoverAndRestoreManifest(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "ad-fixture", Title: "Ad Fixture"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}

	adImage := encodePNG(t, advertisementFixture(1000, 563))
	ordinaryImage := []byte("ordinary comic page")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Path == "/ad.png" {
			_, _ = w.Write(adImage)
			return
		}
		_, _ = w.Write(ordinaryImage)
	}))
	defer server.Close()
	confirmedAd, err := ComputeImageSignature(adImage)
	if err != nil {
		t.Fatal(err)
	}
	confirmedAd.Classification = "confirmed-ad"
	confirmedAd.CopyPath = "sha256-" + confirmedAd.SHA256 + ".png"
	if err := store.SaveAdImageSignature(ctx, confirmedAd); err != nil {
		t.Fatal(err)
	}
	adsDirectory := filepath.Join(root, "Manga", "_ads")
	if err := os.MkdirAll(adsDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adsDirectory, confirmedAd.CopyPath), adImage, 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := model.AdImageRestoreManifest{FormatVersion: adRestoreManifestVersion, KnownAds: []model.AdImageRestoreKnown{}, RemovedPages: []model.AdImageRemovedPage{}}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adsDirectory, "restore-manifest.json"), manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	downloadRoot := filepath.Join(root, "Manga")
	scanner := NewScanner(store, downloadRoot, false, ".cbz")
	removedPageCount := 0
	scanner.SetAdFilteredChapterHook(func(_ model.ExistingChapter, count int) { removedPageCount = count })
	chapter := Chapter{ID: "chapter-1", Title: "Chapter 1", Language: "en"}
	connector := adFixtureConnector{pages: []Page{{URL: server.URL + "/ad.png"}, {URL: server.URL + "/page.png"}}}
	titleKey := ChapterTitleKey(chapter.Title, chapter.Language)
	if err := scanner.downloadChapter(ctx, connector, bookmark, chapter, titleKey); err != nil {
		t.Fatalf("downloadChapter() error = %v", err)
	}
	if removedPageCount != 1 {
		t.Fatalf("ad-filtered download hook received %d removed pages; want 1", removedPageCount)
	}

	downloaded, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
	if err != nil || downloaded.PageCount != 1 {
		t.Fatalf("downloaded chapter = %+v, %v; want only the retained comic page counted", downloaded, err)
	}
	if pages, err := CountCBZPages(downloaded.Path); err != nil || pages != 1 {
		t.Fatalf("CountCBZPages() = %d, %v; want one non-ad page", pages, err)
	}
	cover, err := scanner.FetchDownloadedMangaCoverImage(ctx, bookmark)
	if err != nil || !bytes.Equal(cover, ordinaryImage) {
		t.Fatalf("downloaded cover = %q, %v; want the first retained page %q", cover, err, ordinaryImage)
	}
	manifestBytes, err = os.ReadFile(filepath.Join(adsDirectory, "restore-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.RemovedPages) != 1 {
		t.Fatalf("restore manifest has %d removed-page records; want one", len(manifest.RemovedPages))
	}
	record := manifest.RemovedPages[0]
	archiveHash, err := sha256File(downloaded.Path)
	if err != nil {
		t.Fatal(err)
	}
	if record.ArchivePath == "" || record.ArchiveAfterSHA256 != archiveHash || record.EntryIndex != 0 || record.ImageSHA256 != confirmedAd.SHA256 || record.CopyPath != confirmedAd.CopyPath {
		t.Fatalf("removed-page restore record = %+v; want the archive hash and exact original ad entry", record)
	}
}

func TestAllConfirmedAdPagesAreSkippedWithoutQueueFailure(t *testing.T) {
	for _, mode := range []string{"queue", "manual"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			store, err := model.Open(filepath.Join(root, "library.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			bookmark := model.Bookmark{Connector: "fixture", MangaID: "ad-only", Title: "Ad Only"}
			if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
				t.Fatal(err)
			}

			adImage := encodePNG(t, advertisementFixture(1000, 563))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(adImage)
			}))
			defer server.Close()
			signature, err := ComputeImageSignature(adImage)
			if err != nil {
				t.Fatal(err)
			}
			signature.Classification = "confirmed-ad"
			signature.CopyPath = "sha256-" + signature.SHA256 + ".png"
			if err := store.SaveAdImageSignature(ctx, signature); err != nil {
				t.Fatal(err)
			}

			chapter := Chapter{ID: "chapter-1", Title: "Chapter 1", Language: "en"}
			connector := adFixtureConnector{chapters: []Chapter{chapter}, pages: []Page{{URL: server.URL + "/ad.png"}}}
			scanner := NewScanner(store, filepath.Join(root, "Manga"), false, ".cbz")
			scanner.connectors["fixture"] = connector
			status := model.ScanStatus{}
			if mode == "queue" {
				if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "queued", "", ""); err != nil {
					t.Fatal(err)
				}
				item, found, err := scanner.claimQueuedChapter(ctx)
				if err != nil || !found {
					t.Fatalf("claimQueuedChapter() = found %v, error %v; want one claimed item", found, err)
				}
				if err := scanner.processClaimedQueueChapter(ctx, item, &status); err != nil {
					t.Fatalf("processClaimedQueueChapter() error = %v; want intentional skip", err)
				}
				if status.Errors != 0 {
					t.Fatalf("scan error count = %d; want no connector error for confirmed ads", status.Errors)
				}
			} else {
				if _, err := scanner.DownloadMangaChapter(ctx, bookmark, chapter.ID); err == nil || !strings.Contains(err.Error(), "all 1 chapter pages matched confirmed advertisement images") {
					t.Fatalf("DownloadMangaChapter() error = %v; want the confirmed-ad-only explanation", err)
				}
			}

			states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
			if err != nil {
				t.Fatal(err)
			}
			state, found := states[chapter.ID]
			if !found || state.State != "skipped" || !strings.Contains(state.Error, "all 1 chapter pages matched confirmed advertisement images") {
				t.Fatalf("chapter state = %+v, found=%v; want persisted ad-only skip", state, found)
			}
			if err := scanner.queueChapter(ctx, bookmark, chapter, &status); err != nil || status.Queued != 0 {
				t.Fatalf("queueChapter() status queued %d, error %v; want no retry", status.Queued, err)
			}
			downloaded, err := store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
			if err != nil || len(downloaded) != 0 {
				t.Fatalf("downloaded chapters = %d, error %v; want no empty archive", len(downloaded), err)
			}
			outcomes, err := store.ConnectorOutcomes(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, outcome := range outcomes {
				if outcome.Connector == bookmark.Connector && outcome.Outcome == "error" {
					t.Fatalf("connector outcome = %+v; confirmed ads must not mark the connector failed", outcome)
				}
			}
			counts, err := store.QueueCounts(ctx)
			if err != nil || counts != (model.ChapterQueueCounts{}) {
				t.Fatalf("queue counts = %+v, error %v; want no pending, downloading, or failed entry", counts, err)
			}
		})
	}
}

func TestListMangaChaptersPersistsAndIndexesFetchedMetadata(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Old imported title"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	chapters := []Chapter{{ID: "chapter-1", Title: "Chapter 1", Language: "en", MangaTitle: "Correct title", MangaTags: []string{"Action", "Fantasy"}}}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors = map[string]Connector{"fixture": fixtureConnector{chapters: &chapters}}
	got, err := scanner.ListMangaChapters(ctx, bookmark)
	if err != nil || len(got) != 1 {
		t.Fatalf("ListMangaChapters() = %v, %v", got, err)
	}
	saved, err := store.GetBookmark(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Title != "Correct title" || len(saved.Tags) != 2 || saved.Tags[0] != "Action" || saved.Tags[1] != "Fantasy" {
		t.Fatalf("saved bookmark metadata = title %q tags %v", saved.Title, saved.Tags)
	}
	results, total, err := store.ListBookmarks(ctx, "fantasy", "", 10, 0)
	if err != nil || total != 1 || len(results) != 1 {
		t.Fatalf("search by fetched tag = total %d rows %v err %v", total, results, err)
	}
}

func TestScannerQueuesSelectedChaptersAndPreviewsLivePages(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	chapters := []Chapter{
		{ID: "en-1", Title: "Chapter 1", Language: "en"},
		{ID: "id-1", Title: "Bab 1", Language: "id"},
		{ID: "ja-1", Title: "第1話", Language: "ja"},
	}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors = map[string]Connector{"fixture": fixtureConnector{pageURL: "https://images.example/page-1.jpg", chapters: &chapters}}

	queued, err := scanner.QueueMangaChapters(ctx, bookmark, []string{"en-1", "id-1", "ja-1", "missing", "en-1"})
	if err != nil {
		t.Fatal(err)
	}
	if queued != 2 {
		t.Fatalf("queued count = %d, want 2", queued)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if states["en-1"].State != "queued" || states["id-1"].State != "queued" {
		t.Fatalf("selected chapter states = %+v", states)
	}
	if _, found := states["ja-1"]; found {
		t.Fatalf("unsupported language was queued: %+v", states["ja-1"])
	}
	queued, err = scanner.QueueMangaChapters(ctx, bookmark, []string{"en-1", "id-1"})
	if err != nil || queued != 0 {
		t.Fatalf("duplicate enqueue = %d, %v; want 0, nil", queued, err)
	}

	chapter, pages, err := scanner.PreviewMangaChapter(ctx, bookmark, "en-1")
	if err != nil {
		t.Fatal(err)
	}
	if chapter.ID != "en-1" || len(pages) != 1 || pages[0].URL != "https://images.example/page-1.jpg" {
		t.Fatalf("preview = chapter %+v, pages %+v", chapter, pages)
	}
}

func TestScannerSkipsChaptersCoveredByLinkedSource(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	primary := model.Bookmark{Connector: "mangadex", MangaID: "d-genesis-mdx", Title: "D Genesis - Dungeon ga Dekite 3-nen"}
	alternate := model.Bookmark{Connector: "mangapill", MangaID: "d-genesis-mp", Title: "D Genesis: Dungeon ga Dekite 3-nen"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{primary, alternate}); err != nil {
		t.Fatal(err)
	}

	validPage := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	writeArchive := func(name string) string {
		t.Helper()
		path := filepath.Join(root, name+".cbz")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		archive := zip.NewWriter(file)
		entry, err := archive.Create("001.jpg")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(validPage); err != nil {
			t.Fatal(err)
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}

	for _, chapter := range []struct {
		title, language string
	}{
		{"Vol.01 Ch.0001 (en) [7553500a-a00b-4464-9e4c-3f69fa18340b]", "en"},
		{"Vol.01 Ch.0002 (id) [001c6180-bcf5-45b4-8c0c-8ca7d4cafc7e]", "id"},
	} {
		key := ChapterTitleKey(chapter.title, chapter.language)
		if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
			Connector: primary.Connector, MangaID: primary.MangaID, TitleKey: key, Title: chapter.title, Path: writeArchive(key), PageCount: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveChapter(ctx, primary.Connector, primary.MangaID, "mdx-ch3", "Vol.01 Ch.0003 (en)", "en", "queued", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, primary.Connector, primary.MangaID, "mdx-ch4", "Vol.01 Ch.0004 (en)", "en", "error", "", "offline"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkCanonicalTitleSource(ctx, alternate.Connector, alternate.MangaID, primary.Connector, primary.MangaID); err != nil {
		t.Fatal(err)
	}

	chapters := []Chapter{
		{ID: "mp-ch1", Title: "Chapter 1", Language: "en"},
		{ID: "mt-ch1", Title: "1", Language: "en"},
		{ID: "mp-ch1p2", Title: "Chapter 1 Part 2", Language: "en"},
		{ID: "mp-ch1special", Title: "Chapter 1 Special", Language: "en"},
		{ID: "mp-ch2", Title: "Chapter 2", Language: "en"},
		{ID: "mp-ch3", Title: "Chapter 3", Language: "en"},
		{ID: "mp-ch4", Title: "Chapter 4", Language: "en"},
	}
	scanner := NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	scanner.connectors = map[string]Connector{"mangapill": fixtureConnector{chapters: &chapters}}
	selected := []string{"mp-ch1", "mt-ch1", "mp-ch1p2", "mp-ch1special", "mp-ch2", "mp-ch3", "mp-ch4"}
	queued, err := scanner.QueueMangaChapters(ctx, alternate, selected)
	if err != nil {
		t.Fatal(err)
	}
	if queued != 4 {
		t.Fatalf("QueueMangaChapters() queued %d, want 4 (skip downloaded Ch.1 and queued Ch.3 only)", queued)
	}
	states, err := store.ListChapterQueueStates(ctx, alternate.Connector, alternate.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := states["mp-ch1"]; exists {
		t.Fatalf("duplicate Chapter 1 was queued: %+v", states["mp-ch1"])
	}
	if _, exists := states["mt-ch1"]; exists {
		t.Fatalf("duplicate bare-number Chapter 1 was queued: %+v", states["mt-ch1"])
	}
	if _, exists := states["mp-ch3"]; exists {
		t.Fatalf("chapter already queued on linked source was queued again: %+v", states["mp-ch3"])
	}
	for _, id := range []string{"mp-ch1p2", "mp-ch1special", "mp-ch2", "mp-ch4"} {
		if state, exists := states[id]; !exists || state.State != "queued" {
			t.Errorf("alternate chapter %s state = %+v, exists %v; want queued", id, state, exists)
		}
	}
}

func TestScannerQueuesAlternateWhenLinkedArchiveContainsHTTPErrorPages(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	primary := model.Bookmark{Connector: "kissmangain", MangaID: "kurogane-primary", Title: "Kurogane no Mahoutsukai"}
	alternate := model.Bookmark{Connector: "mangatown", MangaID: "kurogane-alternate", Title: "Kurogane no mahoutsukai"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{primary, alternate}); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, "Chapter 17.cbz")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(archiveFile)
	for _, name := range []string{"0001.jpg", "0002.jpg"} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(`{"code":"not_found","message":"File with such name does not exist.","status":404}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: primary.Connector, MangaID: primary.MangaID,
		TitleKey: ChapterTitleKey("Chapter 17", "en"), Title: "Chapter 17",
		Path: archivePath, PageCount: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkCanonicalTitleSource(ctx, alternate.Connector, alternate.MangaID, primary.Connector, primary.MangaID); err != nil {
		t.Fatal(err)
	}
	chapters := []Chapter{{ID: "mangatown-chapter-17", Title: "Chapter 17", Language: "en"}}
	scanner := NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	scanner.connectors = map[string]Connector{
		alternate.Connector: fixtureConnector{chapters: &chapters},
	}

	queued, err := scanner.QueueMangaChapters(ctx, alternate, []string{"mangatown-chapter-17"})
	if err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("QueueMangaChapters() queued %d chapters; want the alternate for the corrupt two-page archive", queued)
	}
	states, err := store.ListChapterQueueStates(ctx, alternate.Connector, alternate.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if state, found := states["mangatown-chapter-17"]; !found || state.State != "queued" {
		t.Fatalf("alternate chapter state = %+v, found=%v; want queued", state, found)
	}
}

func TestQueueMangaChaptersRequeuesDownloadedRowsWithNoImagePages(t *testing.T) {
	for _, archiveKind := range []string{"invalid zip", "valid zip without image pages"} {
		t.Run(archiveKind, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			store, err := model.Open(filepath.Join(root, "library.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
			if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
				t.Fatal(err)
			}
			brokenPath := filepath.Join(root, "broken.cbz")
			if archiveKind == "invalid zip" {
				if err := os.WriteFile(brokenPath, []byte("not a zip archive"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				file, err := os.Create(brokenPath)
				if err != nil {
					t.Fatal(err)
				}
				archive := zip.NewWriter(file)
				entry, err := archive.Create("0001.ehtml")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := entry.Write([]byte("<html>challenge</html>")); err != nil {
					t.Fatal(err)
				}
				if err := archive.Close(); err != nil {
					t.Fatal(err)
				}
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			titleKey := ChapterTitleKey("Chapter 1", "en")
			if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
				Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: "Chapter 1", Path: brokenPath,
			}); err != nil {
				t.Fatal(err)
			}
			if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "Chapter 1", "en", "downloaded", brokenPath, ""); err != nil {
				t.Fatal(err)
			}
			chapters := []Chapter{{ID: "chapter-1", Title: "Chapter 1", Language: "en"}}
			scanner := NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
			scanner.connectors = map[string]Connector{"fixture": fixtureConnector{chapters: &chapters}}

			queued, err := scanner.QueueMangaChapters(ctx, bookmark, []string{"chapter-1"})
			if err != nil || queued != 1 {
				t.Fatalf("QueueMangaChapters() = %d, %v; want the unusable archive queued for replacement", queued, err)
			}
			state, _, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "en")
			if err != nil || !found || state != "queued" {
				t.Fatalf("chapter state = %q, found %v, err %v; want queued", state, found, err)
			}
		})
	}
}

func TestQueueMangaChaptersRecoversLegacyTitlePrefixedArchive(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v; want one bookmark", added, err)
	}
	chapter := Chapter{ID: "chapter-53", Title: "53", Language: "en"}
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Title, chapter.Language, "error", "", "database was locked after archive install"); err != nil {
		t.Fatal(err)
	}

	canonical, err := store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	downloadDir := filepath.Join(root, "downloads")
	directory := CanonicalTitleSourceDirectory(downloadDir, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, chapter.Language)
	legacyName, err := chapterArchiveFilename(safeComponent(bookmark.Title)+" "+safeComponent(chapter.Title), ".cbz")
	if err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(directory, legacyName)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	archiveFile, err := os.Create(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(archiveFile)
	validPage := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	page, err := archive.Create("0001.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := page.Write(validPage); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}

	chapters := []Chapter{chapter}
	scanner := NewScanner(store, downloadDir, false, ".cbz")
	scanner.connectors = map[string]Connector{"fixture": fixtureConnector{chapters: &chapters}}
	queued, err := scanner.QueueMangaChapters(ctx, bookmark, []string{chapter.ID})
	if err != nil {
		t.Fatalf("QueueMangaChapters() = %d, %v", queued, err)
	}
	if queued != 0 {
		t.Fatalf("QueueMangaChapters() = %d; want zero because a valid local archive should be recovered", queued)
	}
	titleKey := ChapterTitleKey(chapter.Title, chapter.Language)
	downloaded, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
	if err != nil || downloaded.Path != legacyPath || downloaded.PageCount != 1 {
		t.Fatalf("recovered chapter = %+v, %v; want existing archive %q with one page", downloaded, err, legacyPath)
	}
	state, path, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, chapter.ID, chapter.Language)
	if err != nil || !found || state != "downloaded" || path != legacyPath {
		t.Fatalf("chapter state = %q, %q, found=%v, err=%v; want downloaded archive path", state, path, found, err)
	}
}

func TestScannerReplacesInvalidDownloadedArchive(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := model.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	canonical, err := store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(CanonicalTitleSourceDirectory(filepath.Join(root, "downloads"), canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, "en"), "Chapter 1.cbz")
	if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, []byte("not a zip archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	titleKey := ChapterTitleKey("Chapter 1", "en")
	if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID, TitleKey: titleKey, Title: "Chapter 1", Path: output,
	}); err != nil {
		t.Fatal(err)
	}
	pageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("replacement image data"))
	}))
	defer pageServer.Close()
	chapter := Chapter{ID: "chapter-1", Title: "Chapter 1", Language: "en"}
	scanner := NewScanner(store, filepath.Join(root, "downloads"), false, ".cbz")
	var completed model.ExistingChapter
	scanner.SetDownloadedChapterHook(func(item model.ExistingChapter) { completed = item })
	if err := scanner.downloadChapter(ctx, fixtureConnector{pageURL: pageServer.URL + "/page.jpg"}, bookmark, chapter, titleKey); err != nil {
		t.Fatalf("downloadChapter() replacing invalid archive: %v", err)
	}
	if completed.Path != output || completed.PageCount != 1 || completed.TitleKey != titleKey {
		t.Fatalf("download completion hook = %+v; want replacement archive metadata", completed)
	}
	pageCount, err := CountCBZPages(output)
	if err != nil || pageCount != 1 {
		t.Fatalf("replacement archive pages = %d, err %v; want one image page", pageCount, err)
	}
	downloaded, err := store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
	if err != nil || downloaded.PageCount != 1 {
		t.Fatalf("downloaded chapter metadata = %+v, err %v; want page count 1", downloaded, err)
	}
}

func TestScannerQueuesNHentaiChapterWithUnknownLanguageFromEnglishTag(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "nhentai", MangaID: "alpha", Title: "Alpha", Tags: []string{"english"}}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	chapters := []Chapter{{ID: "oneshot", Title: "Oneshot", Language: "other"}}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors = map[string]Connector{"nhentai": fixtureConnector{chapters: &chapters}}

	queued, err := scanner.QueueMangaChapters(ctx, bookmark, []string{"oneshot"})
	if err != nil || queued != 1 {
		t.Fatalf("QueueMangaChapters() = %d, %v; want 1 queued English chapter", queued, err)
	}
	state, _, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "oneshot", "en")
	if err != nil {
		t.Fatal(err)
	}
	if !found || state != "queued" {
		t.Fatalf("English chapter state = %q, found %v; want queued", state, found)
	}
}

func TestQueueWorkerCapsParallelismToDistinctSourcesAndRoundRobins(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("image bytes"))
	}))
	t.Cleanup(imageServer.Close)
	started := make(chan string, 32)
	release := make(chan struct{}, 32)
	connectors := []string{"alpha", "beta", "delta", "epsilon"}
	registered := make(map[string]Connector, len(connectors))
	bookmarks := make([]model.Bookmark, 0, len(connectors))
	for _, connector := range connectors {
		bookmarks = append(bookmarks, model.Bookmark{Connector: connector, MangaID: "manga-" + connector, Title: "Title " + connector})
		registered[connector] = parallelQueueFixtureConnector{id: connector, imageURL: imageServer.URL + "/page.jpg", started: started, release: release}
	}
	if _, err := store.AddBookmarks(ctx, bookmarks); err != nil {
		t.Fatal(err)
	}
	for _, queued := range []struct{ connector, chapter string }{
		{"alpha", "a1"}, {"alpha", "a2"}, {"beta", "b1"}, {"delta", "d1"}, {"epsilon", "e1"},
	} {
		if err := store.SaveChapter(ctx, queued.connector, "manga-"+queued.connector, queued.chapter, "Chapter "+queued.chapter, "en", "queued", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	if err := scanner.SetMaxConcurrentDownloads(16); err != nil {
		t.Fatal(err)
	}
	scanner.connectors = registered
	scanner.startDownloadQueueWorker(ctx)
	initial := make(map[string]bool)
	for len(initial) < 4 {
		select {
		case connector := <-started:
			if initial[connector] {
				t.Fatalf("source %q started a second chapter while its first was active", connector)
			}
			initial[connector] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d distinct sources started; want 4: %v", len(initial), initial)
		}
	}
	for _, connector := range connectors {
		if !initial[connector] {
			t.Fatalf("first four active sources = %v; missing %q", initial, connector)
		}
	}
	select {
	case connector := <-started:
		t.Fatalf("started another chapter from %q while all four eligible sources were active", connector)
	case <-time.After(150 * time.Millisecond):
	}
	for range 4 {
		release <- struct{}{}
	}
	select {
	case connector := <-started:
		if connector != "alpha" {
			t.Fatalf("next round-robin source = %q, want alpha's next chapter after its slot opens", connector)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("alpha's next chapter did not start after an eligible source slot opened")
	}
	for range 16 {
		release <- struct{}{}
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		counts, err := store.QueueCounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if counts.Pending == 0 && counts.Downloading == 0 {
			if counts.Failed != 0 {
				t.Fatalf("queue ended with failed downloads: %+v", counts)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	counts, _ := store.QueueCounts(ctx)
	t.Fatalf("queue did not drain: %+v", counts)
}

func TestScannerQueuesAllSupportedChaptersForABookmark(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if _, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil {
		t.Fatal(err)
	}
	chapters := []Chapter{
		{ID: "en-1", Title: "Chapter 1", Language: "en"},
		{ID: "id-1", Title: "Bab 1", Language: "id"},
		{ID: "ja-1", Title: "第1話", Language: "ja"},
	}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors = map[string]Connector{"fixture": fixtureConnector{chapters: &chapters}}

	queued, total, err := scanner.QueueAllMangaChapters(ctx, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if queued != 2 || total != 3 {
		t.Fatalf("QueueAllMangaChapters() = queued %d, total %d; want 2, 3", queued, total)
	}
	states, err := store.ListChapterQueueStates(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	if states["en-1"].State != "queued" || states["id-1"].State != "queued" {
		t.Fatalf("supported chapter states = %+v", states)
	}
	if _, exists := states["ja-1"]; exists {
		t.Fatalf("unsupported language was queued: %+v", states)
	}
}

func TestScannerDownloadsOnlyEnglishAndIndonesianAndSkipsAgain(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	page := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	pageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(page)
	}))
	defer pageServer.Close()

	directory := t.TempDir()
	chapters := []Chapter{
		{ID: "en-1", Title: "Chapter 1 (en)", Language: "english"},
		{ID: "id-1", Title: "Chapter 1 (id)", Language: "id"},
		{ID: "ja-1", Title: "Chapter 1 (ja)", Language: "ja"},
	}
	scanner := NewScanner(store, directory, false, ".cbz")
	scanner.SetRateLimitSkipDelay(0)
	scanner.connectors = map[string]Connector{"fixture": fixtureConnector{pageURL: pageServer.URL + "/page.jpg", chapters: &chapters}}
	if err := scanner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "complete" || status.Checked != 1 || status.Total != 1 || status.Queued != 2 || status.Errors != 0 {
		t.Fatalf("first scan status = %+v", status)
	}
	summary, err := store.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.DownloadedChapters != 2 {
		t.Fatalf("first scan downloaded chapter count = %d, want 2", summary.DownloadedChapters)
	}
	bookmark, err := store.GetBookmark(ctx, "fixture", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ title, language string }{{"Chapter 1 (en).cbz", "en"}, {"Chapter 1 (id).cbz", "id"}} {
		path := filepath.Join(CanonicalTitleSourceDirectory(directory, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, item.language), item.title)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("backfilled archive %s missing: %v", item.title, err)
		}
	}
	chapters = append(chapters,
		Chapter{ID: "en-2", Title: "Chapter 2 (en)", Language: "english"},
		Chapter{ID: "id-2", Title: "Chapter 2 (id)", Language: "id"},
	)
	if err := scanner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	status, err = store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "complete" || status.Queued != 2 || status.Errors != 0 {
		t.Fatalf("second scan status = %+v", status)
	}
	summary, err = store.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.DownloadedChapters != 4 {
		t.Fatalf("downloaded chapter count = %d, want 4", summary.DownloadedChapters)
	}
	for _, item := range []struct{ title, language string }{{"Chapter 2 (en).cbz", "en"}, {"Chapter 2 (id).cbz", "id"}} {
		path := filepath.Join(CanonicalTitleSourceDirectory(directory, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID, item.language), item.title)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("archive %s missing: %v", item.title, err)
		}
		archive, err := zip.OpenReader(path)
		if err != nil {
			t.Fatalf("open archive %s: %v", path, err)
		}
		if len(archive.File) != 1 || archive.File[0].Name != "0001.jpg" {
			_ = archive.Close()
			t.Fatalf("archive entries for %s = %+v", item.title, archive.File)
		}
		_ = archive.Close()
	}
	if err := scanner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	status, err = store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Queued != 0 || status.Errors != 0 {
		t.Fatalf("second scan should skip already downloaded chapters: %+v", status)
	}
}

func TestScannerRateLimitSkipIsSeparateFromConnectorRetryDeferral(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacy := []byte(`[{"title":{"connector":"Fixture","manga":"Alpha"},"key":{"connector":"fixture","manga":"alpha"}}]`)
	if _, _, err := store.ImportLegacy(ctx, "legacy.json", legacy); err != nil {
		t.Fatal(err)
	}
	connector := &rateLimitFixtureConnector{}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.SetRateLimitSkipDelay(24 * time.Hour)
	scanner.connectors = map[string]Connector{"fixture": connector}

	if err := scanner.run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if connector.calls != 1 {
		t.Fatalf("initial connector checks = %d, want 1", connector.calls)
	}
	if err := scanner.run(ctx, false); err != nil {
		t.Fatal(err)
	}
	status, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if connector.calls != 1 || status.RateLimitSkipped != 1 || status.Deferred != 0 {
		t.Fatalf("recent-check scan: calls=%d, rateLimitSkipped=%d, deferred=%d; want 1, 1, 0", connector.calls, status.RateLimitSkipped, status.Deferred)
	}

	if err := store.SetConnectorCooldown(ctx, "fixture", time.Now().UTC().Add(14*24*time.Hour), "fixture error"); err != nil {
		t.Fatal(err)
	}
	if err := scanner.run(ctx, false); err != nil {
		t.Fatal(err)
	}
	status, err = store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if connector.calls != 1 || status.RateLimitSkipped != 0 || status.Deferred != 1 {
		t.Fatalf("connector cooldown scan: calls=%d, rateLimitSkipped=%d, deferred=%d; want 1, 0, 1", connector.calls, status.RateLimitSkipped, status.Deferred)
	}

	if err := store.ClearConnectorCooldown(ctx, "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordBookmarkScanAttempt(ctx, "fixture", "alpha", time.Now().UTC().Add(-25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := scanner.run(ctx, false); err != nil {
		t.Fatal(err)
	}
	status, err = store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if connector.calls != 2 || status.RateLimitSkipped != 0 || status.Deferred != 0 {
		t.Fatalf("expired rate-limit window scan: calls=%d, rateLimitSkipped=%d, deferred=%d; want 2, 0, 0", connector.calls, status.RateLimitSkipped, status.Deferred)
	}
}

func TestScannerRateLimitSkipDoesNotRequeueCachedFailures(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []model.CachedChapter{{ID: "chapter-1", Title: "Chapter 1", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "Chapter 1", "en", "error", "", "upstream returned HTTP 502"); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordBookmarkScanAttempt(ctx, bookmark.Connector, bookmark.MangaID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	connector := &rateLimitFixtureConnector{}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.SetRateLimitSkipDelay(24 * time.Hour)
	scanner.connectors = map[string]Connector{"fixture": connector}

	if err := scanner.run(ctx, false); err != nil {
		t.Fatal(err)
	}
	state, _, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "chapter-1", "en")
	if err != nil {
		t.Fatal(err)
	}
	status, err := store.ScanStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !found || state != "error" || status.Queued != 0 || status.RateLimitSkipped != 1 || connector.calls != 0 {
		t.Fatalf("recent-failure scan: found=%v state=%q queued=%d rateLimitSkipped=%d calls=%d; want existing error preserved and no connector work", found, state, status.Queued, status.RateLimitSkipped, connector.calls)
	}
}

func TestScannerSkipsDownloadedNHentaiOneshotWithoutRechecking(t *testing.T) {
	for _, fileExists := range []bool{true, false} {
		name := "missing local archive is checked again"
		if fileExists {
			name = "existing local archive skips upstream check"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			bookmark := model.Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/12345/", Title: "Example gallery"}
			if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
				t.Fatalf("AddBookmarks() = %d, %v", added, err)
			}
			archivePath := filepath.Join(t.TempDir(), "Oneshot.cbz")
			if fileExists {
				if err := os.WriteFile(archivePath, []byte("verified local archive"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.RecordDownloadedChapter(ctx, model.ExistingChapter{
				Connector: "nhentai", MangaID: bookmark.MangaID, TitleKey: "oneshot lang en", Title: "Oneshot", Path: archivePath,
			}); err != nil {
				t.Fatal(err)
			}

			connector := &countingNHentaiConnector{}
			scanner := NewScanner(store, t.TempDir(), false, ".cbz")
			scanner.connectors = map[string]Connector{"nhentai": connector}
			if err := scanner.run(ctx, false); err != nil {
				t.Fatal(err)
			}
			status, err := store.ScanStatus(ctx)
			if err != nil {
				t.Fatal(err)
			}
			wantCalls, wantSkips := 1, 0
			if fileExists {
				wantCalls, wantSkips = 0, 1
			}
			if connector.calls != wantCalls || status.OneshotSkipped != wantSkips {
				t.Fatalf("connector calls=%d, oneshotSkipped=%d; want %d and %d", connector.calls, status.OneshotSkipped, wantCalls, wantSkips)
			}
		})
	}
}

func TestScannerRequeuesCachedChaptersWhenRateLimited(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bookmark := model.Bookmark{Connector: "nhentai", MangaID: "https://nhentai.net/g/529925/", Title: "Example gallery"}
	if added, err := store.AddBookmarks(ctx, []model.Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	if err := store.ReplaceChapterCache(ctx, bookmark.Connector, bookmark.MangaID, []model.CachedChapter{{ID: "529925", Title: "Oneshot", Language: "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordBookmarkScanAttempt(ctx, bookmark.Connector, bookmark.MangaID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	connector := &rateLimitFixtureConnector{}
	scanner := NewScanner(store, t.TempDir(), false, ".cbz")
	scanner.connectors = map[string]Connector{"nhentai": connector}

	if err := scanner.run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if connector.calls != 0 {
		t.Fatalf("recently checked connector was called %d times, want 0", connector.calls)
	}
	state, _, found, err := store.ChapterState(ctx, bookmark.Connector, bookmark.MangaID, "529925", "en")
	if err != nil {
		t.Fatal(err)
	}
	if !found || state != "queued" {
		t.Fatalf("cached OneShot state = %q, found %v; want queued", state, found)
	}
}

func TestMangaNelAdapterParsesChapterAndImageSource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha":
			_, _ = fmt.Fprint(w, `<div class="chapter-list"><div class="row"><span><a href="/chapter/2">Manga Alpha Ch. 2</a></span></div></div>`)
		case "/chapter/2":
			_, _ = fmt.Fprint(w, `<div class="container-chapter-reader"><source data-src="/images/2.webp"></div>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := siteConnector{id: "manganel", base: server.URL, kind: "manganel", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "manganel", MangaID: "/manga/alpha", Title: "Manga Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != server.URL+"/chapter/2" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != server.URL+"/images/2.webp" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestMangaHereAdapterResolvesPagedImages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha":
			_, _ = fmt.Fprint(w, `<div id="chapterlist"><ul><li><a href="/manga/alpha/ch1"><p class="title3">Alpha Chapter 1</p></a></li></ul></div>`)
		case "/manga/alpha/ch1":
			_, _ = fmt.Fprint(w, `<script>var chapterid = 12; var imagecount = 2; var guidkey = "abc";</script>`)
		case "/manga/alpha/chapterfun.ashx":
			_, _ = fmt.Fprintf(w, `d[0] = 'https://cdn.example/page%s.jpg';`, r.URL.Query().Get("page"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := siteConnector{id: "mangahere", base: server.URL, kind: "mangahere", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "mangahere", MangaID: "/manga/alpha", Title: "Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://cdn.example/page1.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestWordPressMadaraAdapterReadsChaptersAndPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha/":
			_, _ = fmt.Fprint(w, `<ul><li class="wp-manga-chapter"><a href="/chapter/3">Manga Alpha Chapter 3</a></li></ul>`)
		case "/chapter/3":
			_, _ = fmt.Fprint(w, `<div class="page-break"><source data-src="/pages/3.jpg"></div>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := siteConnector{id: "isekaiscan", base: server.URL, kind: "wordpress", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "isekaiscan", MangaID: "/manga/alpha/", Title: "Manga Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "Chapter 3" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != server.URL+"/pages/3.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestWordPressMadaraAdapterFallsBackToChapterAjax(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha/":
			_, _ = fmt.Fprint(w, `<div id="manga-chapters-holder-1" data-id="42"></div>`)
		case "/manga/alpha/ajax/chapters/":
			_, _ = fmt.Fprint(w, `<div>empty response</div>`)
		case "/wp-admin/admin-ajax.php":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if r.Form.Get("action") != "manga_get_chapters" || r.Form.Get("manga") != "42" {
				t.Errorf("ajax form = %v", r.Form)
			}
			_, _ = fmt.Fprint(w, `<li class="wp-manga-chapter"><a href="/chapter/4">Manga Alpha Chapter 4</a></li>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := siteConnector{id: "isekaiscan", base: server.URL, kind: "wordpress", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "isekaiscan", MangaID: "/manga/alpha/", Title: "Manga Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != server.URL+"/chapter/4" {
		t.Fatalf("chapters = %+v", chapters)
	}
}

func TestHolyMangaAdapterReadsPaginatedChaptersAndSkipsCoverPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha/":
			_, _ = fmt.Fprint(w, `<div class="pagination-container"><div class="pagination"><a class="next" href="/manga/alpha/page-2/">Next</a></div></div>`)
		case "/manga/alpha/page-1/":
			_, _ = fmt.Fprint(w, `<div id="chapterList"><div class="chapters-wrapper"><div class="r1"><h2 class="chap"><a href="/chapter/1">Alpha Chapter 1</a></h2></div></div></div>`)
		case "/manga/alpha/page-2/":
			_, _ = fmt.Fprint(w, `<div id="chapterList"><div class="chapters-wrapper"><div class="r1"><h2 class="chap"><a href="/chapter/2">Alpha Chapter 2</a></h2></div></div></div>`)
		case "/chapter/1":
			_, _ = fmt.Fprint(w, `<div class="chapter-content-inner"><source src="/pages/1.jpg"><source src="/pages/cover.png"></div>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := siteConnector{id: "holymanga", base: server.URL, kind: "holymanga", defaultLanguage: "en"}
	bookmark := model.Bookmark{Connector: "holymanga", MangaID: "/manga/alpha/", Title: "Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Title != "Chapter 1" || chapters[1].ID != server.URL+"/chapter/2" || chapters[0].Language != "en" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != server.URL+"/pages/1.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestIndonesianKomikuAdapterMarksChaptersAsIndonesian(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/alpha":
			_, _ = fmt.Fprint(w, `<table id="Daftar_Chapter"><tr><td class="judulseries"><a href="/chapter/1">Alpha Chapter 1</a></td></tr></table>`)
		case "/chapter/1":
			_, _ = fmt.Fprint(w, `<div id="Baca_Komik"><source data-src="/img/1.webp"></div>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := siteConnector{id: "komiku", base: server.URL, kind: "komiku", defaultLanguage: "id"}
	bookmark := model.Bookmark{Connector: "komiku", MangaID: "/manga/alpha", Title: "Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Language != "id" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != server.URL+"/img/1.webp" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestKomikuAdapterReadsLazyLoadedImageTags(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chapter/1" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<div id="Baca_Komik"><img data-src="/img/1.webp"><img src="/img/2.webp"></div>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "komiku", base: server.URL, kind: "komiku", defaultLanguage: "id"}
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: server.URL + "/chapter/1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != server.URL+"/img/1.webp" || pages[1].URL != server.URL+"/img/2.webp" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestMangaFreakAdapterReadsLazyLoadedImageTags(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chapter/1" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<div class="read_image"><div class="mySlides fade"><img id="gohere" src="/img/1.webp"></div><div class="mySlides fade"><img id="gohere" src="/img/2.webp"></div></div>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "mangafreak", base: server.URL, kind: "mangafreak", defaultLanguage: "en"}
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: server.URL + "/chapter/1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != server.URL+"/img/1.webp" || pages[1].URL != server.URL+"/img/2.webp" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestMangaStreamAdapterReadsEmbeddedPageList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chapter/1" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<script>ts_reader = {"sources":[{"images":["https://img.example/1.jpg","https://img.example/2.jpg"]}]};</script>`)
	}))
	defer server.Close()
	connector := siteConnector{id: "asurascans", base: server.URL, kind: "mangastream", defaultLanguage: "en"}
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: server.URL + "/chapter/1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[1].URL != "https://img.example/2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestKomikIndoMangaStreamAdapterReadsChaptersAndPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/komik/tada-de-wa-dakaremasen/":
			_, _ = fmt.Fprint(w, `<html><h1>Tada de wa Dakaremasen</h1><div id="chapter_list"><a href="/tada-de-wa-dakaremasen-chapter-49/">Chapter 49</a></div></html>`)
		case "/tada-de-wa-dakaremasen-chapter-49/":
			_, _ = fmt.Fprint(w, `<script>ts_reader = {"sources":[{"images":["https://img.example/49-1.jpg","https://img.example/49-2.jpg"]}]};</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	connector := siteConnector{id: "komikindo", base: server.URL, kind: "mangastream", defaultLanguage: "id"}
	bookmark := model.Bookmark{Connector: "komikindo", MangaID: "/komik/tada-de-wa-dakaremasen/", Title: "Tada de wa Dakaremasen"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].ID != server.URL+"/tada-de-wa-dakaremasen-chapter-49/" || chapters[0].Title != "Chapter 49" || chapters[0].Language != "id" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://img.example/49-1.jpg" || pages[1].URL != "https://img.example/49-2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestMangaJarAdapterWalksPaginatedChapterList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/alpha/chaptersList" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("page") == "2" {
			_, _ = fmt.Fprint(w, `<ul class="list-group"><li class="chapter-item"><a href="/chapter/2">Chapter 2</a></li></ul>`)
			return
		}
		_, _ = fmt.Fprint(w, `<div class="pagination"><a href="?page=2">2</a></div><ul class="list-group"><li class="chapter-item"><a href="/chapter/1">Chapter 1</a></li></ul>`)
	}))
	defer server.Close()
	bookmark := model.Bookmark{Connector: "mangajar", MangaID: "/manga/alpha", Title: "Alpha"}
	chapters, err := mangaJarChapters(context.Background(), server.Client(), server.URL, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].ID != server.URL+"/chapter/1" || chapters[1].ID != server.URL+"/chapter/2" {
		t.Fatalf("chapters = %+v", chapters)
	}
}

func TestMangaBuddyAdapterParsesChapterAndImageList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/manga/alpha/chapters":
			_, _ = fmt.Fprint(w, `<a href="/chapter/1"><strong class="chapter-title">Chapter 1</strong></a>`)
		case "/chapter/1":
			_, _ = fmt.Fprint(w, `<script>window.mainServer="https://cdn.example"; window.chapImages="/p1.jpg,/p2.jpg";</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	bookmark := model.Bookmark{Connector: "mangabuddy", MangaID: "/manga/alpha", Title: "Alpha"}
	chapters, err := mangaBuddyChapters(context.Background(), server.Client(), server.URL, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 1 || chapters[0].Title != "Chapter 1" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := mangaBuddyPages(context.Background(), server.Client(), server.URL, chapters[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://cdn.example/p1.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestMangaRawAdapterDetectsChapterLanguage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/alpha/all-chapters/" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<ul class="chapter-list"><li><a href="/chapter/en"><strong class="chapter-title">Chapter 1-en-li</strong></a></li><li><a href="/chapter/eng"><strong class="chapter-title">Chapter 2-eng-li</strong></a></li><li><a href="/chapter/id"><strong class="chapter-title">Chapter 1-id-li</strong></a></li><li><a href="/chapter/ind"><strong class="chapter-title">Chapter 3-ind-li</strong></a></li><li><a href="/chapter/ja"><strong class="chapter-title">Chapter 1-ja-li</strong></a></li></ul>`)
	}))
	defer server.Close()
	bookmark := model.Bookmark{Connector: "mangaraw", MangaID: "/manga/alpha", Title: "Alpha"}
	chapters, err := mangaRawChapters(context.Background(), server.Client(), server.URL, bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 5 || chapters[0].Language != "en" || chapters[1].Language != "en" || chapters[1].Title != "Chapter 2 (en)" || chapters[2].Language != "id" || chapters[3].Language != "id" || chapters[3].Title != "Chapter 3 (id)" || chapters[4].Language != "ja" {
		t.Fatalf("chapters = %+v", chapters)
	}
}

func TestMangaRawAdapterReadsCurrentMgekoImageMarkup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chapter/11" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `<section class="page-in content-wrap"><div id="chapter-reader"><img class="mgr-page" src="https://cdn.example/0.jpg"><img class="mgr-page" src="https://cdn.example/1.jpg"></div></section>`)
	}))
	defer server.Close()

	connector := siteConnector{id: "mangaraw", base: server.URL, kind: "mangaraw"}
	pages, err := connector.ListPages(context.Background(), server.Client(), Chapter{ID: server.URL + "/chapter/11"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://cdn.example/0.jpg" || pages[1].URL != "https://cdn.example/1.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestMangaReaderCMSDecodesImageURLs(t *testing.T) {
	imageURL := base64.StdEncoding.EncodeToString([]byte("https://cdn.example/page.jpg"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `<div id="all"><source class="img-responsive" data-src="%s"></div>`, imageURL)
	}))
	defer server.Close()
	pages, err := mangaReaderPages(context.Background(), server.Client(), server.URL+"/chapter/1")
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != "https://cdn.example/page.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestAnyACGParsesCommaSeparatedReaderImages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `<p id="arraydata">https://cdn.example/1.jpg,https://cdn.example/2.jpg</p>`)
	}))
	defer server.Close()
	pages, err := anyACGPages(context.Background(), server.Client(), server.URL+"/chapter/1")
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[1].URL != "https://cdn.example/2.jpg" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestComicKFiltersLanguagesAndReturnsImagePages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Origin") != "https://comick.dev" || r.Header.Get("Referer") != "https://comick.dev/" {
			t.Errorf("Comick request headers X-Origin=%q Referer=%q; want official comick.dev origin", r.Header.Get("X-Origin"), r.Header.Get("Referer"))
		}
		switch r.URL.Path {
		case "/api/comic/alph0001/chapters":
			if r.URL.Query().Get("page") == "1" {
				_, _ = fmt.Fprint(w, `{"chapters":[{"hid":"en-1","chap":"1","lang":"en","title":"First"},{"hid":"id-1","chap":"1","lang":"id"},{"hid":"ja-1","chap":"1","lang":"ja"}]}`)
			} else {
				_, _ = fmt.Fprint(w, `{"chapters":[]}`)
			}
		case "/api/chapter/en-1":
			_, _ = fmt.Fprint(w, `{"chapter":{"md_images":[{"b2key":"page1.jpg"}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	connector := comicKConnector{apiURL: server.URL + "/api", imageBase: server.URL + "/images"}
	bookmark := model.Bookmark{Connector: "comick", MangaID: "alph0001", Title: "Alpha"}
	chapters, err := connector.ListChapters(context.Background(), server.Client(), bookmark)
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 2 || chapters[0].Language != "en" || chapters[1].Language != "id" {
		t.Fatalf("chapters = %+v", chapters)
	}
	pages, err := connector.ListPages(context.Background(), server.Client(), chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].URL != server.URL+"/images/page1.jpg" || pages[0].Referer != "https://comick.dev/" {
		t.Fatalf("pages = %+v", pages)
	}
}
