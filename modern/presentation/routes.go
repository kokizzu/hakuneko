package presentation

import (
	"context"
	"fmt"
	"path/filepath"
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

func (s *Server) importBookmarks(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 10*time.Second)
	defer cancel()
	report, err := s.library.ImportLegacy(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(report)
}
