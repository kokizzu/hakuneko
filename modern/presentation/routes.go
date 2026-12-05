package presentation

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

type Server struct {
	store        *model.Store
	library      *domain.Library
	scanner      *domain.Scanner
	webDir       string
	databasePath string
	downloadDir  string
}

func New(store *model.Store, library *domain.Library, scanner *domain.Scanner, webDir, databasePath, downloadDir string) *Server {
	return &Server{store: store, library: library, scanner: scanner, webDir: filepath.Clean(webDir), databasePath: databasePath, downloadDir: downloadDir}
}

func (s *Server) App() *fiber.App {
	app := fiber.New(fiber.Config{DisableStartupMessage: true, AppName: "HakuNeko Go"})
	app.Get("/api/status", s.getStatus)
	app.Get("/api/bookmarks", s.getBookmarks)
	app.Get("/api/manga/chapters", s.getMangaChapters)
	app.Post("/api/manga/download", s.downloadMangaChapter)
	app.Get("/api/reader/pages", s.getReaderPages)
	app.Get("/api/reader/page", s.getReaderPage)
	app.Post("/api/import", s.importBookmarks)
	app.Post("/api/scan", s.startScan)
	app.Static("/", s.webDir, fiber.Static{Browse: false})
	return app
}

func (s *Server) getStatus(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
	defer cancel()
	summary, err := s.store.Summary(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	scan, err := s.store.ScanStatus(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	supported, unsupported, err := s.scanner.SupportedBookmarks(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	unsupportedSources, err := s.scanner.UnsupportedSources(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	connectorOutcomes, err := s.store.ConnectorOutcomes(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	message := fmt.Sprintf("Automatic scans check English and Indonesian chapters from %d bookmarked manga. The first scan records the current chapters as a baseline; later scans download chapters added after that baseline. %d bookmarks use connectors still being ported.", supported, unsupported)
	return c.JSON(fiber.Map{
		"app":               "HakuNeko Go",
		"databaseMode":      "go-only",
		"database":          s.databasePath,
		"downloadDirectory": s.downloadDir,
		"bookmarkSource":    s.library.BookmarkSource(),
		"bookmarks":         summary,
		"scan":              scan,
		"scannerAvailable":  supported > 0,
		"scannerMessage":    message,
		"scannerCoverage":   fiber.Map{"supported": supported, "unsupported": unsupported, "unsupportedSources": unsupportedSources},
		"connectorOutcomes": connectorOutcomes,
	})
}

func (s *Server) startScan(c *fiber.Ctx) error {
	started, err := s.scanner.Start()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	status, err := s.store.ScanStatus(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"started": started, "scan": status})
}

func (s *Server) getBookmarks(c *fiber.Ctx) error {
	page := c.QueryInt("page", 1)
	if page < 1 {
		page = 1
	}
	limit := c.QueryInt("limit", 100)
	if limit < 1 || limit > 500 {
		limit = 100
	}
	query := c.Query("q")
	connector := c.Query("connector")
	items, total, err := s.store.ListBookmarks(c.Context(), query, connector, limit, (page-1)*limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"items": items, "total": total, "page": page, "limit": limit})
}

type mangaChapterResponse struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Language     string `json:"language"`
	TitleKey     string `json:"titleKey"`
	Downloaded   bool   `json:"downloaded"`
	Downloadable bool   `json:"downloadable"`
}

func (s *Server) getMangaChapters(c *fiber.Ctx) error {
	connector, mangaID := c.Query("connector"), c.Query("mangaId")
	if connector == "" || mangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 45*time.Second)
	defer cancel()
	bookmark, err := s.store.GetBookmark(ctx, connector, mangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	downloaded, err := s.store.ListDownloadedChapters(ctx, connector, mangaID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	localByKey := make(map[string]model.DownloadedChapter, len(downloaded))
	for _, chapter := range downloaded {
		localByKey[chapter.TitleKey] = chapter
	}
	chapters := make([]mangaChapterResponse, 0, len(downloaded))
	seen := make(map[string]bool, len(downloaded))
	sourceError := ""
	remote, sourceErr := s.scanner.ListMangaChapters(ctx, bookmark)
	if sourceErr != nil {
		sourceError = sourceErr.Error()
	} else {
		for _, chapter := range remote {
			if strings.TrimSpace(chapter.Title) == "" {
				continue
			}
			language := chapter.Language
			titleKey := domain.ChapterTitleKey(chapter.Title, language)
			if titleKey == "" {
				continue
			}
			_, isDownloaded := localByKey[titleKey]
			if isDownloaded {
				seen[titleKey] = true
			}
			chapters = append(chapters, mangaChapterResponse{
				ID: chapter.ID, Title: chapter.Title, Language: language, TitleKey: titleKey,
				Downloaded: isDownloaded, Downloadable: chapter.ID != "" && (language == "en" || language == "id"),
			})
		}
	}
	for _, chapter := range downloaded {
		if !seen[chapter.TitleKey] {
			chapters = append(chapters, mangaChapterResponse{Title: chapter.Title, TitleKey: chapter.TitleKey, Downloaded: true})
		}
	}
	return c.JSON(fiber.Map{"bookmark": bookmark, "chapters": chapters, "sourceError": sourceError})
}

func (s *Server) downloadMangaChapter(c *fiber.Ctx) error {
	var request struct {
		Connector string `json:"connector"`
		MangaID   string `json:"mangaId"`
		ChapterID string `json:"chapterId"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid chapter download request")
	}
	if request.Connector == "" || request.MangaID == "" || request.ChapterID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and chapterId are required")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 3*time.Minute)
	defer cancel()
	bookmark, err := s.store.GetBookmark(ctx, request.Connector, request.MangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	chapter, err := s.scanner.DownloadMangaChapter(ctx, bookmark, request.ChapterID)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	return c.JSON(fiber.Map{"chapter": chapter})
}

func (s *Server) getReaderPages(c *fiber.Ctx) error {
	chapter, archive, err := s.readerArchive(c)
	if err != nil {
		return err
	}
	defer archive.Close()
	pages := make([]fiber.Map, 0)
	for index, file := range archive.File {
		if !isImageFile(file.Name) || file.FileInfo().IsDir() {
			continue
		}
		pages = append(pages, fiber.Map{"index": index, "name": filepath.Base(file.Name)})
	}
	if len(pages) == 0 {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "downloaded chapter archive contains no readable images")
	}
	return c.JSON(fiber.Map{"title": chapter.Title, "pages": pages})
}

func (s *Server) getReaderPage(c *fiber.Ctx) error {
	chapter, archive, err := s.readerArchive(c)
	if err != nil {
		return err
	}
	defer archive.Close()
	pageIndex, err := strconv.Atoi(c.Query("index", "-1"))
	if err != nil || pageIndex < 0 || pageIndex >= len(archive.File) || !isImageFile(archive.File[pageIndex].Name) || archive.File[pageIndex].FileInfo().IsDir() {
		return fiber.NewError(fiber.StatusNotFound, "chapter page not found")
	}
	file := archive.File[pageIndex]
	page, err := file.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not open chapter page")
	}
	defer page.Close()
	data, err := io.ReadAll(io.LimitReader(page, 80<<20+1))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not read chapter page")
	}
	if len(data) > 80<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "chapter page exceeds the 80 MiB reader limit")
	}
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(file.Name)))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	c.Set(fiber.HeaderContentType, contentType)
	c.Set(fiber.HeaderCacheControl, "private, max-age=300")
	_ = chapter
	return c.Send(data)
}

func (s *Server) readerArchive(c *fiber.Ctx) (model.DownloadedChapter, *zip.ReadCloser, error) {
	connector, mangaID, titleKey := c.Query("connector"), c.Query("mangaId"), c.Query("titleKey")
	if connector == "" || mangaID == "" || titleKey == "" {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and titleKey are required")
	}
	chapter, err := s.store.GetDownloadedChapter(c.Context(), connector, mangaID, titleKey)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusNotFound, "downloaded chapter not found")
	}
	if err != nil {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	path, err := s.safeDownloadedPath(chapter.Path)
	if err != nil {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusForbidden, "chapter archive is outside the configured download directory")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return model.DownloadedChapter{}, nil, fiber.NewError(fiber.StatusUnsupportedMediaType, "downloaded chapter is not a readable CBZ archive")
	}
	return chapter, archive, nil
}

func (s *Server) safeDownloadedPath(path string) (string, error) {
	root, err := filepath.EvalSymlinks(s.downloadDir)
	if err != nil {
		root, err = filepath.Abs(s.downloadDir)
	}
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", errors.New("chapter path escapes the download directory")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("chapter archive is not a regular file")
	}
	return resolved, nil
}

func isImageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".avif", ".bmp", ".gif", ".jpeg", ".jpg", ".png", ".webp":
		return true
	default:
		return false
	}
}

func (s *Server) importBookmarks(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 10*time.Second)
	defer cancel()
	report, err := s.library.ImportLegacy(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(report)
}
