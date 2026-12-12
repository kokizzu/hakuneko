package domain

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kokizzu/hakuneko-modern/model"
)

type Library struct {
	store        *model.Store
	bookmarkFile string
}

type ImportReport struct {
	Source   string `json:"source"`
	Imported int    `json:"imported"`
	Changed  bool   `json:"changed"`
}

type DownloadImportReport struct {
	Files int `json:"files"`
	Rows  int `json:"rows"`
}

func NewLibrary(store *model.Store, bookmarkFile string) *Library {
	return &Library{store: store, bookmarkFile: bookmarkFile}
}

func (l *Library) ImportLegacy(ctx context.Context) (ImportReport, error) {
	data, err := os.ReadFile(l.bookmarkFile)
	if err != nil {
		return ImportReport{}, fmt.Errorf("read legacy bookmark file: %w", err)
	}
	count, changed, err := l.store.ImportLegacy(ctx, l.bookmarkFile, data)
	if err != nil {
		return ImportReport{}, err
	}
	return ImportReport{Source: l.bookmarkFile, Imported: count, Changed: changed}, nil
}

func (l *Library) BookmarkSource() string { return l.bookmarkFile }

func (l *Library) RekeyDownloadedChapters(ctx context.Context) error {
	return l.store.RekeyDownloadedChapters(ctx, func(connector, _, mangaTitle, title string) (string, string) {
		if connector == "mangatown" {
			title = stripMangaTitlePrefixFold(title, mangaTitle)
		}
		language := chapterLanguage(title)
		if language == "" && connector != "mangadex" {
			language = "en"
		}
		return title, ChapterTitleKey(title, language)
	})
}

func (l *Library) ImportExistingDownloads(ctx context.Context, baseDir string, useSubdirectory bool, chapterFormat string) (DownloadImportReport, error) {
	if baseDir == "" {
		return DownloadImportReport{}, fmt.Errorf("existing manga directory is not configured")
	}
	if chapterFormat == "" {
		chapterFormat = ".cbz"
	}
	const pageSize = 500
	entries := make([]model.ExistingChapter, 0, 32768)
	for offset := 0; ; offset += pageSize {
		bookmarks, total, err := l.store.ListBookmarks(ctx, "", "", pageSize, offset)
		if err != nil {
			return DownloadImportReport{}, err
		}
		for _, bookmark := range bookmarks {
			mangaDir := baseDir
			if useSubdirectory {
				name := bookmark.ConnectorName
				if name == "" {
					name = bookmark.Connector
				}
				mangaDir = filepath.Join(mangaDir, sanitizeLegacyPath(name))
			}
			mangaDir = filepath.Join(mangaDir, sanitizeLegacyPath(bookmark.Title))
			children, err := os.ReadDir(mangaDir)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return DownloadImportReport{}, fmt.Errorf("read existing chapter directory: %w", err)
			}
			for _, child := range children {
				chapterTitle := child.Name()
				if !child.IsDir() {
					if !strings.EqualFold(filepath.Ext(chapterTitle), chapterFormat) {
						continue
					}
					chapterTitle = strings.TrimSuffix(chapterTitle, filepath.Ext(chapterTitle))
				}
				if bookmark.Connector == "mangatown" {
					chapterTitle = stripMangaTitlePrefixFold(chapterTitle, bookmark.Title)
				}
				language := chapterLanguage(chapterTitle)
				if language == "" && bookmark.Connector != "mangadex" {
					language = "en"
				}
				titleKey := ChapterTitleKey(chapterTitle, language)
				if titleKey == "" {
					continue
				}
				chapterPath := filepath.Join(mangaDir, child.Name())
				pageCount := 0
				existing, existingErr := l.store.GetDownloadedChapter(ctx, bookmark.Connector, bookmark.MangaID, titleKey)
				if existingErr == nil {
					pageCount = existing.PageCount
				} else if !errors.Is(existingErr, sql.ErrNoRows) && !errors.Is(existingErr, os.ErrNotExist) {
					return DownloadImportReport{}, fmt.Errorf("inspect existing chapter metadata for %s: %w", chapterPath, existingErr)
				}
				if pageCount == 0 {
					pageCount, _ = CountCBZPages(chapterPath)
				}
				entries = append(entries, model.ExistingChapter{
					Connector: bookmark.Connector,
					MangaID:   bookmark.MangaID,
					TitleKey:  titleKey,
					Title:     chapterTitle,
					Path:      chapterPath,
					PageCount: pageCount,
				})
			}
		}
		if offset+len(bookmarks) >= total || len(bookmarks) == 0 {
			break
		}
	}
	rows, err := l.store.ImportExistingChapters(ctx, entries)
	if err != nil {
		return DownloadImportReport{}, err
	}
	return DownloadImportReport{Files: len(entries), Rows: rows}, nil
}

func stripMangaTitlePrefixFold(title, mangaTitle string) string {
	title = strings.TrimSpace(title)
	mangaTitle = strings.TrimSpace(mangaTitle)
	if title == "" || mangaTitle == "" {
		return title
	}
	titleRunes := []rune(title)
	mangaTitleRunes := []rune(mangaTitle)
	if len(titleRunes) <= len(mangaTitleRunes) || !strings.EqualFold(string(titleRunes[:len(mangaTitleRunes)]), mangaTitle) {
		return title
	}
	remainder := string(titleRunes[len(mangaTitleRunes):])
	first, _ := utf8.DecodeRuneInString(remainder)
	if !unicode.IsSpace(first) && !strings.ContainsRune(":-–—.#", first) {
		return title
	}
	return strings.TrimLeft(remainder, " \t\r\n:-–—.#")
}

func NormalizeChapterTitle(title string) string {
	title = strings.ToLower(strings.TrimSpace(title))
	if bracket := strings.LastIndex(title, "["); bracket >= 0 && strings.HasSuffix(title, "]") {
		title = strings.TrimSpace(title[:bracket])
	}
	for _, suffix := range []string{"(en)", "(id)", "(english)", "(indonesian)"} {
		title = strings.TrimSpace(strings.TrimSuffix(title, suffix))
	}
	var normalized strings.Builder
	space := true
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			normalized.WriteRune(r)
			space = false
		} else if !space {
			normalized.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(normalized.String())
}

func ChapterTitleKey(title, language string) string {
	key := NormalizeChapterTitle(title)
	if language == "" {
		return key
	}
	return key + " lang " + normalizeLanguage(language)
}

func chapterLanguage(title string) string {
	lower := strings.ToLower(title)
	if strings.Contains(lower, "(id)") || strings.Contains(lower, "(indonesian)") {
		return "id"
	}
	if strings.Contains(lower, "(en)") || strings.Contains(lower, "(english)") {
		return "en"
	}
	return ""
}

func sanitizeLegacyPath(value string) string {
	var safe strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) || r == '/' {
			continue
		}
		safe.WriteRune(r)
	}
	return strings.TrimRight(strings.TrimSpace(safe.String()), ". ")
}
