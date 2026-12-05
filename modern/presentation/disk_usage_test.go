package presentation

import (
	"path/filepath"
	"testing"
)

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
