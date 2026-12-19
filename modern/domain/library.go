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
	Files                       int `json:"files"`
	Rows                        int `json:"rows"`
	InvalidDirectoryRowsRemoved int `json:"invalidDirectoryRowsRemoved"`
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
		switch connector {
		case "mangatown":
			title = stripMangaTitlePrefixFold(title, mangaTitle)
		case "asurascans":
			title = cleanAsuraChapterTitle(title)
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
	invalidDirectoryRowsRemoved := 0
	for offset := 0; ; offset += pageSize {
		bookmarks, total, err := l.store.ListBookmarks(ctx, "", "", pageSize, offset)
		if err != nil {
			return DownloadImportReport{}, err
		}
		for _, bookmark := range bookmarks {
			canonical, err := l.store.CanonicalTitleForSource(ctx, bookmark.Connector, bookmark.MangaID)
			if err != nil {
				return DownloadImportReport{}, fmt.Errorf("resolve canonical title for %s/%s: %w", bookmark.Connector, bookmark.MangaID, err)
			}
			canonicalRoot := CanonicalTitleSourceRoot(baseDir, canonical.DirectoryName, bookmark.Connector, bookmark.MangaID)
			type chapterDirectory struct {
				path, language string
				filesOnly      bool
				canonical      bool
			}
			sourceDirs := make([]chapterDirectory, 0, 4)
			canonicalLanguages, err := os.ReadDir(canonicalRoot)
			if err != nil && !os.IsNotExist(err) {
				return DownloadImportReport{}, fmt.Errorf("read canonical title directory %q: %w", canonicalRoot, err)
			}
			for _, languageDir := range canonicalLanguages {
				isDir, statErr := directoryEntryIsDir(languageDir)
				if statErr != nil {
					return DownloadImportReport{}, fmt.Errorf("inspect canonical language directory %q: %w", filepath.Join(canonicalRoot, languageDir.Name()), statErr)
				}
				if isDir {
					sourceDirs = append(sourceDirs, chapterDirectory{path: filepath.Join(canonicalRoot, languageDir.Name()), language: languageDir.Name(), canonical: true})
				}
			}
			legacyDir := baseDir
			if useSubdirectory {
				name := bookmark.ConnectorName
				if name == "" {
					name = bookmark.Connector
				}
				legacyDir = filepath.Join(legacyDir, sanitizeLegacyPath(name))
			}
			legacyDir = filepath.Join(legacyDir, sanitizeLegacyPath(bookmark.Title))
			if legacyDir != canonicalRoot {
				titleRoot := filepath.Join(baseDir, sanitizeLegacyPath(canonical.DirectoryName))
				sourceDirs = append(sourceDirs, chapterDirectory{path: legacyDir, filesOnly: legacyDir == titleRoot})
			}
			seenTitleKeys := make(map[string]struct{})
			for _, sourceDir := range sourceDirs {
				children, err := os.ReadDir(sourceDir.path)
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					return DownloadImportReport{}, fmt.Errorf("read existing chapter directory %q: %w", sourceDir.path, err)
				}
				for _, child := range children {
					if strings.EqualFold(child.Name(), "_variants") {
						if sourceDir.canonical {
							removed, err := l.removeVariantDirectoryMarker(ctx, bookmark, sourceDir.path, child.Name(), baseDir)
							if err != nil {
								return DownloadImportReport{}, err
							}
							if removed {
								invalidDirectoryRowsRemoved++
							}
						}
						continue
					}
					if sourceDir.filesOnly {
						isDir, statErr := directoryEntryIsDir(child)
						if statErr != nil {
							return DownloadImportReport{}, fmt.Errorf("inspect existing chapter entry %q: %w", filepath.Join(sourceDir.path, child.Name()), statErr)
						}
						if isDir {
							continue
						}
					}
					chapterTitle := child.Name()
					if !child.IsDir() {
						if !strings.EqualFold(filepath.Ext(chapterTitle), chapterFormat) {
							continue
						}
						chapterTitle = strings.TrimSuffix(chapterTitle, filepath.Ext(chapterTitle))
					}
					if bookmark.Connector == "mangatown" {
						chapterTitle = stripMangaTitlePrefixFold(chapterTitle, bookmark.Title)
					} else if bookmark.Connector == "asurascans" {
						chapterTitle = cleanAsuraChapterTitle(chapterTitle)
					}
					language := chapterLanguage(chapterTitle)
					if language == "" {
						language = strings.ToLower(sourceDir.language)
					}
					if language == "" && bookmark.Connector != "mangadex" {
						language = "en"
					}
					titleKey := ChapterTitleKey(chapterTitle, language)
					if titleKey == "" {
						continue
					}
					if _, duplicate := seenTitleKeys[titleKey]; duplicate {
						continue
					}
					seenTitleKeys[titleKey] = struct{}{}
					chapterPath := filepath.Join(sourceDir.path, child.Name())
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
		}
		if offset+len(bookmarks) >= total || len(bookmarks) == 0 {
			break
		}
	}
	rows, err := l.store.ImportExistingChapters(ctx, entries)
	if err != nil {
		return DownloadImportReport{}, err
	}
	return DownloadImportReport{Files: len(entries), Rows: rows, InvalidDirectoryRowsRemoved: invalidDirectoryRowsRemoved}, nil
}

// SSHFS may return DT_UNKNOWN entries, for which DirEntry.IsDir reports false.
// Fall back to the entry's metadata wherever directory traversal depends on it.
func directoryEntryIsDir(entry os.DirEntry) (bool, error) {
	if entry.IsDir() {
		return true, nil
	}
	info, err := entry.Info()
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

func (l *Library) removeVariantDirectoryMarker(ctx context.Context, bookmark model.Bookmark, directory, markerName, root string) (bool, error) {
	markerPath := filepath.Join(directory, markerName)
	markerInfo, err := os.Stat(markerPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect reserved variants directory %q: %w", markerPath, err)
	}
	if !markerInfo.IsDir() {
		return false, nil
	}
	downloaded, err := l.store.ListDownloadedChapters(ctx, bookmark.Connector, bookmark.MangaID)
	if err != nil {
		return false, fmt.Errorf("inspect reserved variants directory marker for %s/%s: %w", bookmark.Connector, bookmark.MangaID, err)
	}
	markerPath = filepath.Clean(markerPath)
	matches := make([]model.DownloadedChapter, 0, 1)
	for _, existing := range downloaded {
		if !strings.EqualFold(strings.TrimSpace(existing.Title), markerName) {
			continue
		}
		storedPath := existing.Path
		if !filepath.IsAbs(storedPath) {
			storedPath = filepath.Join(root, storedPath)
		}
		if filepath.Clean(storedPath) == markerPath {
			matches = append(matches, existing)
		}
	}
	if len(matches) == 0 {
		return false, nil
	}
	if len(matches) != 1 {
		return false, fmt.Errorf("reserved variants directory %q has %d matching download mappings for %s/%s", markerPath, len(matches), bookmark.Connector, bookmark.MangaID)
	}
	existing := matches[0]
	removed, err := l.store.ForgetDownloadedChapterMapping(ctx, bookmark.Connector, bookmark.MangaID, existing.TitleKey, existing.Path)
	if err != nil {
		return false, fmt.Errorf("remove reserved variants directory marker for %s/%s: %w", bookmark.Connector, bookmark.MangaID, err)
	}
	return removed, nil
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
	runes := []rune(title)
	var normalized strings.Builder
	space := true
	for index, r := range runes {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			normalized.WriteRune(r)
			space = false
		} else if r == '.' && index > 0 && index+1 < len(runes) && unicode.IsNumber(runes[index-1]) && unicode.IsNumber(runes[index+1]) {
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
