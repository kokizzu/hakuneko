package model

import (
	"context"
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
