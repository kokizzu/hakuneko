package model

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kokizzu/gotro/S"
)

type Bookmark struct {
	Connector          string                 `json:"connector"`
	ConnectorName      string                 `json:"connectorName"`
	MangaID            string                 `json:"mangaId"`
	Title              string                 `json:"title"`
	Tags               []string               `json:"tags,omitempty"`
	ImportedAt         time.Time              `json:"importedAt"`
	LastDownloadedAt   *time.Time             `json:"lastDownloadedAt,omitempty"`
	DownloadedBytes    int64                  `json:"downloadedBytes"`
	DownloadedChapters int                    `json:"downloadedChapters"`
	DownloadedPages    int                    `json:"downloadedPages"`
	PendingPageCounts  int                    `json:"pendingPageCounts"`
	PageCountsReady    bool                   `json:"pageCountsReady"`
	KnownChapters      int                    `json:"knownChapters"`
	FullyDownloaded    bool                   `json:"fullyDownloaded"`
	LastReadChapter    string                 `json:"lastReadChapter,omitempty"`
	LastReadChapterID  string                 `json:"lastReadChapterId,omitempty"`
	LastReadTitleKey   string                 `json:"lastReadTitleKey,omitempty"`
	LastReadConnector  string                 `json:"lastReadConnector,omitempty"`
	LastReadMangaID    string                 `json:"lastReadMangaId,omitempty"`
	LastReadStatus     string                 `json:"lastReadStatus,omitempty"`
	ReadingState       string                 `json:"readingState,omitempty"`
	LastReadPage       int                    `json:"lastReadPage,omitempty"`
	LastReadAt         *time.Time             `json:"lastReadAt,omitempty"`
	Rating             *float64               `json:"rating,omitempty"`
	RatingCount        *int64                 `json:"ratingCount,omitempty"`
	RatingMatchedTitle string                 `json:"ratingMatchedTitle,omitempty"`
	RatingMALID        string                 `json:"ratingMalId,omitempty"`
	RatingSourceURL    string                 `json:"ratingSourceUrl,omitempty"`
	RatingMatchStatus  string                 `json:"ratingMatchStatus,omitempty"`
	RatingUpdatedAt    *time.Time             `json:"ratingUpdatedAt,omitempty"`
	CanonicalTitleID   string                 `json:"canonicalTitleId,omitempty"`
	DirectoryName      string                 `json:"directoryName,omitempty"`
	Sources            []CanonicalTitleSource `json:"sources,omitempty"`
	SourceCount        int                    `json:"sourceCount,omitempty"`
}

type ReadingProgress struct {
	Connector    string    `json:"connector"`
	MangaID      string    `json:"mangaId"`
	ChapterID    string    `json:"chapterId,omitempty"`
	TitleKey     string    `json:"titleKey,omitempty"`
	ChapterTitle string    `json:"chapterTitle"`
	Status       string    `json:"status"`
	Page         int       `json:"page"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

const (
	ReadingStatusStarted = "started"
	ReadingStatusRead    = "read"
)

type ExistingChapter struct {
	Connector string
	MangaID   string
	TitleKey  string
	Title     string
	Path      string
	PageCount int
}

type DownloadedChapterFileSize struct {
	Connector string
	MangaID   string
	TitleKey  string
	Bytes     int64
}

type DownloadedChapterArchiveStats struct {
	Connector     string
	MangaID       string
	TitleKey      string
	Path          string
	PageCount     int
	FileSizeBytes int64
}

type legacyBookmark struct {
	Title struct {
		Connector legacyScalar `json:"connector"`
		Manga     legacyScalar `json:"manga"`
	} `json:"title"`
	Key struct {
		Connector legacyScalar `json:"connector"`
		Manga     legacyScalar `json:"manga"`
	} `json:"key"`
}

type legacyScalar string

func (s *legacyScalar) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*s = ""
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*s = legacyScalar(text)
		return nil
	}
	if _, err := strconv.ParseFloat(string(data), 64); err == nil {
		*s = legacyScalar(string(data))
		return nil
	}
	return fmt.Errorf("expected a string or number, got %s", data)
}

func decodeLegacyBookmarks(data []byte) ([]Bookmark, error) {
	var rows []legacyBookmark
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	bookmarks := make([]Bookmark, 0, len(rows))
	for _, row := range rows {
		connector := strings.ToLower(strings.TrimSpace(string(row.Key.Connector)))
		mangaID := strings.TrimSpace(string(row.Key.Manga))
		if connector == "" || mangaID == "" {
			continue
		}
		bookmarks = append(bookmarks, Bookmark{
			Connector:     connector,
			ConnectorName: strings.TrimSpace(string(row.Title.Connector)),
			MangaID:       mangaID,
			Title:         strings.TrimSpace(S.IfEmpty(string(row.Title.Manga), mangaID)),
		})
	}
	return bookmarks, nil
}
