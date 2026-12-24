package domain

import (
	"archive/zip"
	"image"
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
	validPage := encodePNG(t, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	for _, name := range []string{"001.jpg", "002.webp", "003.png", "notes.txt", "nested/", "nested/004.jpeg", "page-without-extension"} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "nested/" {
			continue
		}
		data := validPage
		if name == "notes.txt" {
			data = []byte("notes")
		}
		if _, err := entry.Write(data); err != nil {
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
	if got != 5 {
		t.Fatalf("CountCBZPages() = %d; want 5 image pages including the extensionless JPEG", got)
	}
}

func TestCountValidatedCBZPagesRejectsErrorBodiesNamedAsImages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "http-error-pages.cbz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for name, contents := range map[string][]byte{
		"001.jpg": encodePNG(t, image.NewRGBA(image.Rect(0, 0, 2, 2))),
		"002.jpg": []byte(`{"code":"not_found","message":"File with such name does not exist.","status":404}`),
		"003.jpg": nil,
		"004.jpg": {0xff, 0xd8, 0xff, 0xd9},
	} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := CountValidatedCBZPages(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != 0 {
		t.Fatalf("CountValidatedCBZPages() = %d; want zero because the archive contains invalid image entries", got)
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

func TestArchivePageSequenceDigestUsesOrderedImageBytes(t *testing.T) {
	writeArchive := func(path string, entries map[string][]byte, order []string) {
		t.Helper()
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		archive := zip.NewWriter(file)
		for _, name := range order {
			entry, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write(entries[name]); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}

	directory := t.TempDir()
	first := filepath.Join(directory, "first.cbz")
	second := filepath.Join(directory, "same-pages-different-zip.cbz")
	reversed := filepath.Join(directory, "reversed.cbz")
	pageOne := []byte{0xff, 0xd8, 0xff, 0x10}
	pageTwo := []byte{0xff, 0xd8, 0xff, 0x20}
	writeArchive(first, map[string][]byte{"001.jpg": pageOne, "002.jpg": pageTwo, "notes.txt": []byte("ignored")}, []string{"001.jpg", "notes.txt", "002.jpg"})
	writeArchive(second, map[string][]byte{"a.png": pageOne, "b.webp": pageTwo, "notes.txt": []byte("different note")}, []string{"a.png", "notes.txt", "b.webp"})
	writeArchive(reversed, map[string][]byte{"001.jpg": pageTwo, "002.jpg": pageOne}, []string{"001.jpg", "002.jpg"})

	firstDigest, firstCount, err := ArchivePageSequenceDigest(first)
	if err != nil {
		t.Fatal(err)
	}
	secondDigest, secondCount, err := ArchivePageSequenceDigest(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstCount != 2 || secondCount != 2 || firstDigest != secondDigest {
		t.Fatalf("same ordered page bytes = (%d, %s), (%d, %s); want equal two-page sequences", firstCount, firstDigest, secondCount, secondDigest)
	}
	reversedDigest, reversedCount, err := ArchivePageSequenceDigest(reversed)
	if err != nil {
		t.Fatal(err)
	}
	if reversedCount != 2 || reversedDigest == firstDigest {
		t.Fatalf("reversed page sequence = (%d, %s); want two pages with a different digest", reversedCount, reversedDigest)
	}
}

func TestJPEGMimeUsesRecognizedCBZPageExtension(t *testing.T) {
	if got := pageExtension("https://images.example/page", "image/jpeg"); got != ".jpg" {
		t.Fatalf("pageExtension() = %q; want .jpg", got)
	}
}
