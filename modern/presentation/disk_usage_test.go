package presentation

import (
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestSummarizeDownloadedUsageByConnector(t *testing.T) {
	usage := summarizeConnectorStorage(map[string]model.DownloadedUsage{
		downloadUsageKey("alpha", "manga-1"): {Bytes: 9, Chapters: 2},
		downloadUsageKey("alpha", "manga-2"): {Bytes: 4, Chapters: 1},
		downloadUsageKey("beta", "manga-3"):  {Bytes: 7, Chapters: 1},
	})
	if len(usage) != 2 {
		t.Fatalf("connector storage entries = %+v, want two connectors", usage)
	}
	if usage[0].Connector != "alpha" || usage[0].Titles != 2 || usage[0].Chapters != 3 || usage[0].Bytes != 13 {
		t.Fatalf("largest connector storage = %+v, want alpha: 2 titles, 3 chapters, 13 bytes", usage[0])
	}
	if usage[1].Connector != "beta" || usage[1].Titles != 1 || usage[1].Chapters != 1 || usage[1].Bytes != 7 {
		t.Fatalf("second connector storage = %+v, want beta: 1 title, 1 chapter, 7 bytes", usage[1])
	}
}

func TestStatFilesystemForPathUsesNearestExistingParent(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "not-created", "manga")

	filesystem, measuredPath, fallback, err := statFilesystemForPath(missing)
	if err != nil {
		t.Fatal(err)
	}
	if !fallback || measuredPath != root {
		t.Fatalf("statFilesystemForPath() path=%q fallback=%v; want nearest existing parent %q", measuredPath, fallback, root)
	}
	if filesystem.Blocks == 0 || filesystem.Bsize == 0 {
		t.Fatalf("filesystem details are empty: %+v", filesystem)
	}
}

func TestStatFilesystemForPathRejectsEmptyPath(t *testing.T) {
	if _, _, _, err := statFilesystemForPath(""); err == nil {
		t.Fatal("empty download path unexpectedly returned filesystem data")
	}
}
