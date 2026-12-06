package domain

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestCountCBZPagesCountsImageEntriesOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chapter.cbz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for _, name := range []string{"001.jpg", "002.webp", "003.png", "notes.txt", "nested/", "nested/004.jpeg"} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "nested/" {
			continue
		}
		if _, err := entry.Write([]byte("page")); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := CountCBZPages(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != 4 {
		t.Fatalf("CountCBZPages() = %d; want 4 image pages", got)
	}
}

func TestCountCBZPagesRejectsInvalidArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid.cbz")
	if err := os.WriteFile(path, []byte("not a zip archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CountCBZPages(path); err == nil {
		t.Fatal("CountCBZPages() accepted an invalid archive")
	}
}
