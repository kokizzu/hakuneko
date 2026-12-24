package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func TestRunInventoryFindsExactAdsAndRepeatedFirstPagesAndResumes(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "library.sqlite")
	store, err := model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	adImage := inventoryTestPNG(t, 1000, 563, color.RGBA{R: 220, G: 50, B: 70, A: 255})
	confirmedAd, err := domain.ComputeImageSignature(adImage)
	if err != nil {
		t.Fatal(err)
	}
	confirmedAd.Classification = "confirmed-ad"
	confirmedAd.CopyPath = "sha256-" + confirmedAd.SHA256 + ".png"
	if err := store.SaveAdImageSignature(ctx, confirmedAd); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	adsDirectory := filepath.Join(root, "Manga", "_ads")
	if err := os.MkdirAll(adsDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adsDirectory, confirmedAd.CopyPath), adImage, 0o600); err != nil {
		t.Fatal(err)
	}
	firstPage := inventoryTestPNG(t, 64, 40, color.RGBA{R: 40, G: 160, B: 80, A: 255})
	otherFirstPage := inventoryTestPNG(t, 65, 41, color.RGBA{R: 160, G: 40, B: 80, A: 255})
	otherPage := inventoryTestPNG(t, 31, 47, color.RGBA{R: 20, G: 40, B: 220, A: 255})
	decodedAd, _, err := image.Decode(bytes.NewReader(adImage))
	if err != nil {
		t.Fatal(err)
	}
	var reencodedAd bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&reencodedAd, decodedAd); err != nil {
		t.Fatal(err)
	}
	writeInventoryArchive(t, filepath.Join(root, "Manga", "Title A", "Chapter 1.cbz"), firstPage, adImage, otherPage)
	writeInventoryArchive(t, filepath.Join(root, "Manga", "Title B", "Chapter 1.cbz"), firstPage, otherPage)
	writeInventoryArchive(t, filepath.Join(root, "Manga", "Title C", "Chapter 1.cbz"), adImage, otherPage)
	writeInventoryArchive(t, filepath.Join(root, "Manga", "Title D", "Chapter 1.cbz"), reencodedAd.Bytes(), otherPage)
	writeInventoryArchive(t, filepath.Join(root, "Manga", "Title E", "Chapter 1.cbz"), otherFirstPage, otherPage, reencodedAd.Bytes())
	writeInventoryArchive(t, filepath.Join(root, "Manga", "King of Apocalypse", "Ch.472.cbz"), adImage)

	inventoryPath := filepath.Join(root, "state", "inventory.sqlite")
	planPath := filepath.Join(root, "state", "inventory-plan.json")
	opts := inventoryOptions{
		DatabasePath: databasePath, InventoryPath: inventoryPath, Root: filepath.Join(root, "Manga"),
		PlanPath: planPath, ExcludeTitle: "King of Apocalypse", ProgressEvery: 0, Workers: 2,
	}

	firstRun, err := runInventory(ctx, opts)
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if firstRun.ArchivesProcessed != 5 || firstRun.ArchivesSkipped != 0 || firstRun.ArchivesWithErrors != 0 || firstRun.ExactConfirmedMatches != 2 || firstRun.NearConfirmedCandidates != 2 || firstRun.RepeatedFirstPageGroups != 2 {
		t.Fatalf("first run summary = %+v; want 5 processed, 2 exact matches, 2 review candidates, and 2 repeated first-page groups", firstRun)
	}
	planBytes, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	var plan inventoryPlan
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Version != 1 {
		t.Fatalf("inventory plan version = %d; want cleanup-compatible version 1", plan.Version)
	}
	if len(plan.ExactConfirmedMatches) != 2 || plan.ExactConfirmedMatches[0].EntryIndex != 1 || plan.ExactConfirmedMatches[0].ArchivePath != "Title A/Chapter 1.cbz" {
		t.Fatalf("exact confirmed plan = %+v; want the known ad in Title A page 2 and on Title C's cover", plan.ExactConfirmedMatches)
	}
	if len(plan.RepeatedFirstPages) != 2 {
		t.Fatalf("repeated first-page plan = %+v; want exact and perceptual groups", plan.RepeatedFirstPages)
	}
	groupMatches := map[string]bool{}
	for _, group := range plan.RepeatedFirstPages {
		groupMatches[group.MatchType] = len(group.Occurrences) == 2
	}
	if !groupMatches["sha256"] || !groupMatches["perceptual-hash"] {
		t.Fatalf("repeated first-page match types = %+v; want two-page exact and perceptual groups", plan.RepeatedFirstPages)
	}
	report, err := writeInventoryPlan(ctx, opts)
	if err != nil {
		t.Fatalf("regenerate report: %v", err)
	}
	if !report.Complete || report.Summary.ArchivesIndexed != 5 {
		t.Fatalf("regenerated report = %+v; want a complete report with five indexed archives", report)
	}
	changedExclusions := opts
	changedExclusions.ExcludeTitle = "Different title"
	if _, err := writeInventoryPlan(ctx, changedExclusions); err == nil {
		t.Fatal("report accepted exclusions that do not match the completed scan")
	}
	if len(plan.NearConfirmedCandidates) != 2 {
		t.Fatalf("perceptual review candidates = %+v; want the first-page and last-page re-encoded ads", plan.NearConfirmedCandidates)
	}
	candidatePositions := map[string]struct{ first, last bool }{}
	for _, candidate := range plan.NearConfirmedCandidates {
		if candidate.ConfirmedAdSHA256 != confirmedAd.SHA256 {
			t.Fatalf("perceptual candidate %s matched signature %s; want %s", candidate.ArchivePath, candidate.ConfirmedAdSHA256, confirmedAd.SHA256)
		}
		candidatePositions[candidate.ArchivePath] = struct{ first, last bool }{candidate.FirstPage, candidate.LastPage}
	}
	if candidatePositions["Title D/Chapter 1.cbz"] != (struct{ first, last bool }{first: true, last: false}) {
		t.Fatalf("first-page candidate position = %+v; want first only", candidatePositions["Title D/Chapter 1.cbz"])
	}
	if candidatePositions["Title E/Chapter 1.cbz"] != (struct{ first, last bool }{first: false, last: true}) {
		t.Fatalf("last-page candidate position = %+v; want last only", candidatePositions["Title E/Chapter 1.cbz"])
	}
	for _, match := range plan.ExactConfirmedMatches {
		if match.ArchivePath == "King of Apocalypse/Ch.472.cbz" {
			t.Fatal("inventory included the excluded active title")
		}
	}

	secondRun, err := runInventory(ctx, opts)
	if err != nil {
		t.Fatalf("resumed run: %v", err)
	}
	if secondRun.ArchivesProcessed != 0 || secondRun.ArchivesSkipped != 5 {
		t.Fatalf("resumed run summary = %+v; want all unchanged archives skipped", secondRun)
	}

	writeInventoryArchive(t, filepath.Join(root, "Manga", "Title B", "Chapter 1.cbz"), otherPage)
	thirdRun, err := runInventory(ctx, opts)
	if err != nil {
		t.Fatalf("changed-file run: %v", err)
	}
	if thirdRun.ArchivesProcessed != 1 || thirdRun.ArchivesSkipped != 4 || thirdRun.RepeatedFirstPageGroups != 1 {
		t.Fatalf("changed-file run summary = %+v; want only the changed archive rescanned and the exact duplicate removed", thirdRun)
	}
	planBytes, err = os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.RepeatedFirstPages) != 1 || plan.RepeatedFirstPages[0].MatchType != "perceptual-hash" || plan.RepeatedFirstPages[0].Count != 2 {
		t.Fatalf("remaining repeated first-page plan = %+v; want the visually identical re-encoded pair", plan.RepeatedFirstPages)
	}

	newConfirmedAd, err := domain.ComputeImageSignature(otherPage)
	if err != nil {
		t.Fatal(err)
	}
	newConfirmedAd.Classification = "confirmed-ad"
	newConfirmedAd.CopyPath = "sha256-" + newConfirmedAd.SHA256 + ".png"
	if err := os.WriteFile(filepath.Join(adsDirectory, newConfirmedAd.CopyPath), otherPage, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err = model.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAdImageSignature(ctx, newConfirmedAd); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := writeInventoryPlan(ctx, opts); err == nil {
		t.Fatal("report accepted a confirmed-ad catalog changed since the last scan")
	}
	changedCatalogRun, err := runInventory(ctx, opts)
	if err != nil {
		t.Fatalf("rescan after confirmed-ad catalog change: %v", err)
	}
	if changedCatalogRun.ArchivesProcessed != 5 || changedCatalogRun.ArchivesSkipped != 0 || changedCatalogRun.ExactConfirmedMatches != 7 {
		t.Fatalf("catalog-change rescan = %+v; want all five archives rescanned and all seven exact entries discovered", changedCatalogRun)
	}

	scoped := opts
	scoped.IncludePath = "Title C"
	scoped.PlanPath = filepath.Join(root, "state", "scoped-plan.json")
	scopedRun, err := runInventory(ctx, scoped)
	if err != nil {
		t.Fatalf("scoped inventory run: %v", err)
	}
	if scopedRun.ArchivesProcessed != 1 || scopedRun.ArchivesSkipped != 0 || scopedRun.ExactConfirmedMatches != 2 {
		t.Fatalf("scoped run summary = %+v; want only Title C and its two confirmed ads", scopedRun)
	}
	scopedPlanBytes, err := os.ReadFile(scoped.PlanPath)
	if err != nil {
		t.Fatal(err)
	}
	var scopedPlan inventoryPlan
	if err := json.Unmarshal(scopedPlanBytes, &scopedPlan); err != nil {
		t.Fatal(err)
	}
	if scopedPlan.IncludedPath != "Title C" || scopedPlan.Summary.ArchivesIndexed != 1 || len(scopedPlan.ExactConfirmedMatches) != 2 {
		t.Fatalf("scoped plan = %+v; want Title C only with its two confirmed ads", scopedPlan)
	}
	if _, err := writeInventoryPlan(ctx, scoped); err != nil {
		t.Fatalf("regenerate scoped report: %v", err)
	}
}

func TestOpenInventoryDBMigratesLastPageAndInvalidatesOldRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy-inventory.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacySchema := `
CREATE TABLE inventory_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE archives (archive_path TEXT PRIMARY KEY, byte_size INTEGER NOT NULL, mtime_ns INTEGER NOT NULL, status TEXT NOT NULL, error TEXT NOT NULL DEFAULT '', scanned_at INTEGER NOT NULL);
CREATE TABLE image_occurrences (archive_path TEXT NOT NULL, entry_index INTEGER NOT NULL, entry_name TEXT NOT NULL, entry_crc32 INTEGER NOT NULL, entry_size INTEGER NOT NULL, sha256 TEXT NOT NULL, perceptual_hash TEXT NOT NULL DEFAULT '', width INTEGER NOT NULL DEFAULT 0, height INTEGER NOT NULL DEFAULT 0, format TEXT NOT NULL DEFAULT '', first_page INTEGER NOT NULL DEFAULT 0, confirmed_ad_sha256 TEXT NOT NULL DEFAULT '', PRIMARY KEY (archive_path,entry_index));
CREATE TABLE present_archives (archive_path TEXT PRIMARY KEY);
INSERT INTO inventory_meta(key,value) VALUES('schema_version','1'),('root','/library'),('included_path',''),('ad_fingerprint','same-catalog'),('complete','1');
INSERT INTO archives(archive_path,byte_size,mtime_ns,status,error,scanned_at) VALUES('Title/Chapter.cbz',123,456,'ok','',1);`
	if _, err := db.Exec(legacySchema); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := openInventoryDB(path)
	if err != nil {
		t.Fatalf("open legacy inventory: %v", err)
	}
	defer store.db.Close()
	var lastPageColumn int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('image_occurrences') WHERE name='last_page'`).Scan(&lastPageColumn); err != nil {
		t.Fatal(err)
	}
	if lastPageColumn != 1 {
		t.Fatalf("last_page column count = %d; want 1", lastPageColumn)
	}
	if _, err := buildInventoryPlan(ctx, store.db, "/library", nil, "", nil); err == nil {
		t.Fatal("legacy inventory report was accepted without last-page signatures")
	}
	if err := store.startRun(ctx, "/library", nil, "", "same-catalog"); err != nil {
		t.Fatalf("start migrated inventory run: %v", err)
	}
	unchanged, err := store.isUnchanged(ctx, "Title/Chapter.cbz", 123, 456)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged {
		t.Fatal("legacy archive row was treated as current after adding last-page signatures")
	}
}

func TestNormalizeInventoryIncludePath(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
		bad   bool
	}{
		{name: "whole root", want: ""},
		{name: "relative directory", input: "MangaHasu/Title Name", want: "MangaHasu/Title Name"},
		{name: "reject absolute path", input: "/MangaHasu/Title Name", bad: true},
		{name: "reject parent traversal", input: "MangaHasu/../Other", bad: true},
		{name: "reject dot", input: ".", bad: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normalizeInventoryIncludePath(test.input)
			if test.bad {
				if err == nil {
					t.Fatalf("normalizeInventoryIncludePath(%q) = %q, want error", test.input, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("normalizeInventoryIncludePath(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func inventoryTestPNG(t *testing.T, width, height int, fill color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			shade := uint8((x*7 + y*11) % 19)
			img.SetRGBA(x, y, color.RGBA{R: fill.R + shade, G: fill.G + shade, B: fill.B + shade, A: 255})
		}
	}
	var output bytes.Buffer
	if err := png.Encode(&output, img); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func writeInventoryArchive(t *testing.T, path string, pages ...[]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for index, page := range pages {
		entry, err := writer.Create("page" + string(rune('1'+index)) + ".png")
		if err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if _, err := entry.Write(page); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
