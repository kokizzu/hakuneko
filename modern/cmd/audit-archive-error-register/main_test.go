package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func writeZip(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, contents := range entries {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestInspectArchiveUsesExactArchiveAndEntryNames(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "Series_[edition]", "Chapter [extra].cbz")
	writeZip(t, archivePath, map[string][]byte{
		"[page]01.jpg": []byte("<!doctype html><title>gateway error</title>"),
		"02.png":       pngBytes(t),
	})

	evidence := inspectArchive(root, filepath.Join("Series_[edition]", "Chapter [extra].cbz"))
	if evidence.Status != "zip-integrity-passed" {
		t.Fatalf("status = %q, want zip-integrity-passed (%s)", evidence.Status, evidence.Detail)
	}
	if evidence.EntryCount != 2 || evidence.ImageCount != 1 || evidence.HTMLCount != 1 {
		t.Fatalf("counts = entries:%d images:%d html:%d", evidence.EntryCount, evidence.ImageCount, evidence.HTMLCount)
	}
	if evidence.ImageNamedNonImageCount != 1 {
		t.Fatalf("image-named nonimage count = %d, want 1", evidence.ImageNamedNonImageCount)
	}
	if got := evidence.PageEntryOrder; len(got) != 1 || got[0].Name != "02.png" {
		t.Fatalf("page entry order = %#v, want [02.png]", got)
	}
}

func TestInspectArchiveDistinguishesZeroAndUnknownContainers(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "empty.cbz"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unknown.cbz"), []byte("not an archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := inspectArchive(root, "empty.cbz"); got.Status != "zero-byte-file" || got.Bytes != 0 {
		t.Fatalf("empty evidence = %#v", got)
	}
	if got := inspectArchive(root, "unknown.cbz"); got.Status != "unrecognized-container" {
		t.Fatalf("unknown evidence status = %q, want unrecognized-container", got.Status)
	}
}

func TestInspectArchiveRejectsEscapingPaths(t *testing.T) {
	root := t.TempDir()
	if got := inspectArchive(root, filepath.Join("..", "outside.cbz")); got.Status != "rejected-path" {
		t.Fatalf("status = %q, want rejected-path", got.Status)
	}
}

func TestFieldAssessmentsKeepUnknownsExplicit(t *testing.T) {
	var source json.RawMessage = json.RawMessage(`{"status":"unverified-current-source","note":"no current upstream evidence"}`)
	var permission json.RawMessage = json.RawMessage(`{"status":"unverified","nextTrigger":"verify before recovery"}`)
	var order json.RawMessage = json.RawMessage(`{"status":"no exact pair comparison in matched saved reports","comparisons":[]}`)
	if got := assessSourceAvailability(source).Level; got != "unverified" {
		t.Fatalf("source level = %q, want unverified", got)
	}
	if got := assessRetrievalPermission(permission).Level; got != "unverified" {
		t.Fatalf("permission level = %q, want unverified", got)
	}
	if got := assessOrderedPageMapping(order).Level; got != "unverified" {
		t.Fatalf("order level = %q, want unverified", got)
	}
	pageOnly := json.RawMessage(`{"status":"user-authorized page-only preview comparison completed; full-chapter retrieval permission not asserted"}`)
	if got := assessRetrievalPermission(pageOnly).Level; got != "page-preview-only" {
		t.Fatalf("page-only permission level = %q, want page-preview-only", got)
	}
	metadata := json.RawMessage(`{"status":"fresh exact chapter metadata and live page-list available; image payload availability unverified"}`)
	if got := assessSourceAvailability(metadata).Level; got != "metadata-or-partial-availability" {
		t.Fatalf("metadata source level = %q, want metadata-or-partial-availability", got)
	}
}

func TestEvidenceRefsIncludeExactRegisterPointerAndSavedReport(t *testing.T) {
	value := json.RawMessage(`{"pageSequenceReport":{"path":"/state/sequence.json"},"endpoint":"/api/reader/pages"}`)
	got := evidenceRefs("/state/register.json", 7, "orderedPageEvidence", value)
	if len(got) != 3 || got[0] != "/state/register.json#/rows/7/orderedPageEvidence" || got[1] != "/api/reader/pages" || got[2] != "/state/sequence.json" {
		t.Fatalf("evidence refs = %#v", got)
	}
}

func TestReportWriterDoesNotOverwriteExistingReport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeReport(path, report{SchemaVersion: 1}); err == nil {
		t.Fatal("writeReport unexpectedly overwrote an existing report")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep" {
		t.Fatalf("existing report changed to %q", got)
	}
}
