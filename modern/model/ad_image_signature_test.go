package model

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdImageSignaturePersistsAndDoesNotDowngradeConfirmedAd(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	signature := AdImageSignature{
		SHA256:         strings.Repeat("a", 64),
		PerceptualHash: strings.Repeat("b", 16),
		Width:          1000,
		Height:         563,
		Format:         "png",
		Classification: "confirmed-ad",
		Description:    "User supplied translator promotion image",
		Source:         "user example",
		CopyPath:       "sha256-sample.png",
	}
	if err := store.SaveAdImageSignature(ctx, signature); err != nil {
		t.Fatalf("SaveAdImageSignature() error = %v", err)
	}

	signature.Classification = "candidate"
	signature.Description = "automatically rediscovered duplicate"
	if err := store.SaveAdImageSignature(ctx, signature); err != nil {
		t.Fatalf("SaveAdImageSignature(candidate) error = %v", err)
	}
	got, err := store.ListAdImageSignatures(ctx, "confirmed-ad")
	if err != nil {
		t.Fatalf("ListAdImageSignatures() error = %v", err)
	}
	if len(got) != 1 || got[0].Classification != "confirmed-ad" || got[0].Width != 1000 || got[0].Height != 563 || got[0].Description != "automatically rediscovered duplicate" {
		t.Fatalf("persisted ad signature = %+v; want the confirmed ad with refreshed metadata", got)
	}
	signature.Classification = "not-ad"
	signature.Description = "manually reviewed as a false positive"
	if err := store.SaveAdImageSignature(ctx, signature); err != nil {
		t.Fatalf("SaveAdImageSignature(not-ad) error = %v", err)
	}
	got, err = store.ListAdImageSignatures(ctx, "not-ad")
	if err != nil || len(got) != 1 || got[0].Description != signature.Description {
		t.Fatalf("explicit correction did not replace confirmed classification: got=%+v err=%v", got, err)
	}
}

func TestAdImageSignatureRejectsInvalidHashesAndClassification(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	invalid := []AdImageSignature{
		{SHA256: "bad", PerceptualHash: strings.Repeat("b", 16), Width: 1, Height: 1, Classification: "candidate"},
		{SHA256: strings.Repeat("a", 64), PerceptualHash: "bad", Width: 1, Height: 1, Classification: "candidate"},
		{SHA256: strings.Repeat("a", 64), PerceptualHash: strings.Repeat("b", 16), Width: 1, Height: 1, Classification: "maybe"},
	}
	for _, signature := range invalid {
		if err := store.SaveAdImageSignature(context.Background(), signature); err == nil {
			t.Errorf("SaveAdImageSignature(%+v) succeeded; want validation error", signature)
		}
	}
}

func TestUpdateDownloadedChapterArchiveStatsPreservesDownloadTime(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bookmark := Bookmark{Connector: "fixture", MangaID: "alpha", Title: "Alpha"}
	if added, err := store.AddBookmarks(ctx, []Bookmark{bookmark}); err != nil || added != 1 {
		t.Fatalf("AddBookmarks() = %d, %v", added, err)
	}
	archivePath := filepath.Join(root, "chapter.cbz")
	if err := os.WriteFile(archivePath, []byte("fixture archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDownloadedChapter(ctx, ExistingChapter{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1", Title: "Chapter 1", Path: archivePath, PageCount: 9,
	}); err != nil {
		t.Fatal(err)
	}
	var beforeDownloadedAt int64
	if err := store.db.QueryRowContext(ctx, `SELECT downloaded_at FROM downloaded_chapters WHERE connector='fixture' AND manga_id='alpha' AND title_key='chapter 1'`).Scan(&beforeDownloadedAt); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateDownloadedChapterArchiveStats(ctx, []DownloadedChapterArchiveStats{{
		Connector: "fixture", MangaID: "alpha", TitleKey: "chapter 1", Path: archivePath, PageCount: 8, FileSizeBytes: 1234,
	}}); err != nil {
		t.Fatal(err)
	}
	var pageCount int
	var sizeBytes int64
	var afterDownloadedAt int64
	if err := store.db.QueryRowContext(ctx, `SELECT page_count,file_size_bytes,downloaded_at FROM downloaded_chapters WHERE connector='fixture' AND manga_id='alpha' AND title_key='chapter 1'`).Scan(&pageCount, &sizeBytes, &afterDownloadedAt); err != nil {
		t.Fatal(err)
	}
	if pageCount != 8 || sizeBytes != 1234 {
		t.Fatalf("archive stats = pages %d, bytes %d; want 8 pages and 1234 bytes", pageCount, sizeBytes)
	}
	if afterDownloadedAt != beforeDownloadedAt {
		t.Fatalf("download timestamp changed from %d to %d", beforeDownloadedAt, afterDownloadedAt)
	}
}

func TestWithAdImageRestoreManifestLockRequiresConfirmedSignature(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	called := false
	if err := store.WithAdImageRestoreManifestLock(ctx, func() error { called = true; return nil }); err == nil || called {
		t.Fatalf("lock without a confirmed signature returned %v and called=%v", err, called)
	}
	if err := store.SaveAdImageSignature(ctx, AdImageSignature{
		SHA256: strings.Repeat("a", 64), PerceptualHash: strings.Repeat("b", 16), Width: 1, Height: 1,
		Classification: "confirmed-ad", CopyPath: "a.png",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.WithAdImageRestoreManifestLock(ctx, func() error { called = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("manifest update callback did not run")
	}
}
