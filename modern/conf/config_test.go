package conf

import (
	"path/filepath"
	"testing"
)

func TestLoadHonorsDownloadDirectoryWithoutLegacySettings(t *testing.T) {
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	t.Setenv("HAKUNEKO_DATA_DIR", filepath.Join(root, "data"))
	t.Setenv("HAKUNEKO_DOWNLOAD_DIR", downloadDir)
	t.Setenv("HAKUNEKO_LEGACY_BOOKMARKS", filepath.Join(root, "missing-bookmarks.json"))
	t.Setenv("HAKUNEKO_LEGACY_SETTINGS", filepath.Join(root, "missing-settings.json"))

	config, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if config.DownloadDir != downloadDir {
		t.Fatalf("download directory = %q, want %q", config.DownloadDir, downloadDir)
	}
}
