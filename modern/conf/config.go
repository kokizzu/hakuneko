package conf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kokizzu/gotro/S"
)

type Config struct {
	Address             string
	DataDir             string
	DatabasePath        string
	LegacyBookmark      string
	LegacySettings      string
	DownloadDir         string
	UseSubdirectory     bool
	ChapterFormat       string
	WebDir              string
	ConnectorRetryHours int
	RateLimitSkipHours  int
}

const defaultConnectorRetryHours = 14 * 24
const defaultRateLimitSkipHours = 24

func Load() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}
	dataDir := S.IfEmpty(os.Getenv("HAKUNEKO_DATA_DIR"), filepath.Join(home, ".local", "share", "hakuneko-go"))
	config := Config{
		Address:             S.IfEmpty(os.Getenv("HAKUNEKO_ADDR"), "127.0.0.1:4077"),
		DataDir:             dataDir,
		DatabasePath:        filepath.Join(dataDir, "library.sqlite"),
		LegacyBookmark:      S.IfEmpty(os.Getenv("HAKUNEKO_LEGACY_BOOKMARKS"), filepath.Join(home, ".config", "hakuneko-desktop", "hakuneko.bookmarks")),
		LegacySettings:      S.IfEmpty(os.Getenv("HAKUNEKO_LEGACY_SETTINGS"), filepath.Join(home, ".config", "hakuneko-desktop", "hakuneko.settings")),
		DownloadDir:         filepath.Join(home, "Documents", "Mangas"),
		ChapterFormat:       ".cbz",
		WebDir:              S.IfEmpty(os.Getenv("HAKUNEKO_WEB_DIR"), filepath.Join("svelte", "dist")),
		ConnectorRetryHours: connectorRetryHours(os.Getenv("HAKUNEKO_CONNECTOR_RETRY_HOURS")),
		RateLimitSkipHours:  rateLimitSkipHours(os.Getenv("HAKUNEKO_RATE_LIMIT_SKIP_HOURS")),
	}
	if raw, readErr := os.ReadFile(config.LegacySettings); readErr == nil {
		var settings struct {
			BaseDirectory   string `json:"baseDirectory"`
			UseSubdirectory bool   `json:"useSubdirectory"`
			ChapterFormat   string `json:"chapterFormat"`
		}
		if json.Unmarshal(raw, &settings) == nil {
			config.DownloadDir = S.IfEmpty(settings.BaseDirectory, config.DownloadDir)
			config.UseSubdirectory = settings.UseSubdirectory
			config.ChapterFormat = S.IfEmpty(settings.ChapterFormat, config.ChapterFormat)
		}
	}
	config.DownloadDir = S.IfEmpty(os.Getenv("HAKUNEKO_DOWNLOAD_DIR"), config.DownloadDir)
	return config, nil
}

func connectorRetryHours(raw string) int {
	if strings.TrimSpace(raw) == "" {
		return defaultConnectorRetryHours
	}
	hours, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || hours < 0 {
		return defaultConnectorRetryHours
	}
	return hours
}

func rateLimitSkipHours(raw string) int {
	if strings.TrimSpace(raw) == "" {
		return defaultRateLimitSkipHours
	}
	hours, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || hours < 0 || hours > 24*365 {
		return defaultRateLimitSkipHours
	}
	return hours
}
