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

func TestConnectorRetryHours(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  int
	}{
		{name: "default", input: "", want: 14 * 24},
		{name: "configured", input: "36", want: 36},
		{name: "disabled", input: "0", want: 0},
		{name: "invalid", input: "many", want: 14 * 24},
		{name: "negative", input: "-1", want: 14 * 24},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := connectorRetryHours(test.input); got != test.want {
				t.Fatalf("connectorRetryHours(%q) = %d, want %d", test.input, got, test.want)
			}
		})
	}
}

func TestRateLimitSkipHours(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  int
	}{
		{name: "default", input: "", want: 24},
		{name: "configured", input: "6", want: 6},
		{name: "disabled", input: "0", want: 0},
		{name: "invalid", input: "many", want: 24},
		{name: "negative", input: "-1", want: 24},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := rateLimitSkipHours(test.input); got != test.want {
				t.Fatalf("rateLimitSkipHours(%q) = %d, want %d", test.input, got, test.want)
			}
		})
	}
}
