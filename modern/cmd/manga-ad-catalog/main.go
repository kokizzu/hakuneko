package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

const restoreManifestVersion = 1
const defaultAdDescription = "Translator or fansubber promotional image confirmed from the user-provided example"
const defaultAdEvidence = "provided example image inspected by the user and assistant"

type restoreManifest = model.AdImageRestoreManifest
type knownAdImage = model.AdImageRestoreKnown

func main() {
	database := flag.String("database", "", "HakuNeko SQLite database")
	adsDir := flag.String("ads-dir", "", "directory for ad image copies and restore-manifest.json")
	sample := flag.String("sample", "", "user-provided ad image to register as confirmed")
	description := flag.String("description", defaultAdDescription, "why the image is classified as an advertisement")
	source := flag.String("source", "", "where the sample image was found (defaults to the sample filename)")
	evidence := flag.String("evidence", defaultAdEvidence, "review evidence supporting the classification")
	flag.Parse()
	if err := seedImageWithMetadata(context.Background(), *database, *adsDir, *sample, *description, *source, *evidence); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func seedImage(ctx context.Context, databasePath, adsDir, samplePath string) error {
	return seedImageWithMetadata(ctx, databasePath, adsDir, samplePath, defaultAdDescription, "user-provided image: "+filepath.Base(samplePath), defaultAdEvidence)
}

func seedImageWithMetadata(ctx context.Context, databasePath, adsDir, samplePath, description, source, evidence string) error {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(adsDir) == "" || strings.TrimSpace(samplePath) == "" {
		return errors.New("--database, --ads-dir, and --sample are required")
	}
	if strings.TrimSpace(description) == "" || strings.TrimSpace(evidence) == "" {
		return errors.New("--description and --evidence must be non-empty")
	}
	if strings.TrimSpace(source) == "" {
		source = "sample file: " + filepath.Base(samplePath)
	}
	info, err := os.Stat(samplePath)
	if err != nil {
		return fmt.Errorf("inspect sample image: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 80<<20 {
		return fmt.Errorf("sample image must be a non-empty regular file no larger than 80 MiB")
	}
	contents, err := os.ReadFile(samplePath)
	if err != nil {
		return fmt.Errorf("read sample image: %w", err)
	}
	signature, err := domain.ComputeImageSignature(contents)
	if err != nil {
		return fmt.Errorf("signature sample image: %w", err)
	}
	extension, err := imageFileExtension(signature.Format)
	if err != nil {
		return err
	}
	if err := ensureAdsDirectory(adsDir); err != nil {
		return err
	}
	manifestPath := filepath.Join(adsDir, "restore-manifest.json")
	manifest, err := readRestoreManifest(manifestPath)
	if err != nil {
		return err
	}
	copyName := "sha256-" + signature.SHA256 + extension
	copyPath := filepath.Join(adsDir, copyName)
	if err := ensureImageCopy(copyPath, contents, signature.SHA256); err != nil {
		return err
	}
	signature.Classification = "confirmed-ad"
	signature.Description = strings.TrimSpace(description)
	signature.Source = strings.TrimSpace(source)
	signature.CopyPath = copyName

	store, err := model.Open(databasePath)
	if err != nil {
		return fmt.Errorf("open ad image database: %w", err)
	}
	if err := store.SaveAdImageSignature(ctx, signature); err != nil {
		_ = store.Close()
		return err
	}
	if err := store.Close(); err != nil {
		return fmt.Errorf("close ad image database: %w", err)
	}

	now := time.Now().UTC()
	updated := knownAdImage{
		SHA256: signature.SHA256, ByteSize: signature.ByteSize,
		PerceptualAlgo: signature.PerceptualAlgo, PerceptualHash: signature.PerceptualHash,
		Width: signature.Width, Height: signature.Height, Format: signature.Format,
		Classification: signature.Classification, Description: signature.Description,
		Source: signature.Source, Evidence: strings.TrimSpace(evidence),
		CopyPath: copyName, RecordedAt: now,
	}
	replaced := false
	for index := range manifest.KnownAds {
		if manifest.KnownAds[index].SHA256 == signature.SHA256 {
			updated.RecordedAt = manifest.KnownAds[index].RecordedAt
			manifest.KnownAds[index] = updated
			replaced = true
			break
		}
	}
	if !replaced {
		manifest.KnownAds = append(manifest.KnownAds, updated)
	}
	manifest.UpdatedAt = now
	if err := writeRestoreManifest(manifestPath, manifest); err != nil {
		return err
	}

	fmt.Printf("Registered confirmed ad image %s (%dx%d %s); preserved copy %s and updated %s\n", signature.SHA256, signature.Width, signature.Height, signature.Format, copyPath, manifestPath)
	return nil
}

func imageFileExtension(format string) (string, error) {
	switch strings.ToLower(format) {
	case "jpeg":
		return ".jpg", nil
	case "png":
		return ".png", nil
	case "gif":
		return ".gif", nil
	case "webp":
		return ".webp", nil
	case "bmp":
		return ".bmp", nil
	case "tiff":
		return ".tif", nil
	default:
		return "", fmt.Errorf("unsupported sample image format %q", format)
	}
}

func ensureAdsDirectory(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("advertisement archive path is not a directory: %s", path)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect advertisement archive directory: %w", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("create advertisement archive directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("verify advertisement archive directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("advertisement archive path is not a directory: %s", path)
	}
	return nil
}

func ensureImageCopy(path string, contents []byte, expectedSHA256 string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("ad image copy path is not a regular file: %s", path)
		}
		stored, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read existing ad image copy: %w", err)
		}
		if imageSHA256(stored) != expectedSHA256 {
			return fmt.Errorf("existing ad image copy has a different SHA-256: %s", path)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect ad image copy path: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return ensureImageCopy(path, contents, expectedSHA256)
	}
	if err != nil {
		return fmt.Errorf("create ad image copy without overwriting: %w", err)
	}
	complete := false
	defer func() {
		_ = file.Close()
		if !complete {
			_ = os.Remove(path)
		}
	}()
	if err := file.Chmod(0o644); err != nil {
		return fmt.Errorf("set ad image copy mode: %w", err)
	}
	written, err := file.Write(contents)
	if err != nil {
		return fmt.Errorf("write ad image copy: %w", err)
	}
	if written != len(contents) {
		return fmt.Errorf("write ad image copy: wrote %d of %d bytes", written, len(contents))
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync ad image copy: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close ad image copy: %w", err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("verify ad image copy: %w", err)
	}
	if imageSHA256(stored) != expectedSHA256 {
		return fmt.Errorf("written ad image copy has a different SHA-256: %s", path)
	}
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync ad image copy directory: %w", err)
	}
	complete = true
	return nil
}

func readRestoreManifest(path string) (restoreManifest, error) {
	manifest := restoreManifest{FormatVersion: restoreManifestVersion, KnownAds: []knownAdImage{}, RemovedPages: []model.AdImageRemovedPage{}}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return manifest, nil
	}
	if err != nil {
		return restoreManifest{}, fmt.Errorf("inspect restore manifest: %w", err)
	}
	if !info.Mode().IsRegular() {
		return restoreManifest{}, fmt.Errorf("restore manifest is not a regular file: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return restoreManifest{}, fmt.Errorf("read restore manifest: %w", err)
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return restoreManifest{}, fmt.Errorf("decode restore manifest: %w", err)
	}
	if manifest.FormatVersion != restoreManifestVersion {
		return restoreManifest{}, fmt.Errorf("unsupported restore manifest version %d", manifest.FormatVersion)
	}
	if manifest.KnownAds == nil {
		manifest.KnownAds = []knownAdImage{}
	}
	if manifest.RemovedPages == nil {
		manifest.RemovedPages = []model.AdImageRemovedPage{}
	}
	return manifest, nil
}

func writeRestoreManifest(path string, manifest restoreManifest) error {
	contents, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode restore manifest: %w", err)
	}
	contents = append(contents, '\n')
	file, err := os.CreateTemp(filepath.Dir(path), ".restore-manifest-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary restore manifest: %w", err)
	}
	temporary := file.Name()
	defer func() {
		_ = file.Close()
		_ = os.Remove(temporary)
	}()
	if err := file.Chmod(0o644); err != nil {
		return fmt.Errorf("set restore manifest mode: %w", err)
	}
	if _, err := file.Write(contents); err != nil {
		return fmt.Errorf("write restore manifest: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync restore manifest: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close restore manifest: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("publish restore manifest: %w", err)
	}
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync restore manifest directory: %w", err)
	}
	return nil
}

func imageSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
