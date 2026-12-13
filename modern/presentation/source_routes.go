package presentation

import (
	"errors"
	"strings"
	"time"
	txt "unicode"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func (s *Server) getSources(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"items": domain.AvailableSources()})
}

type mangaURLImportFailure struct {
	URL   string `json:"url"`
	Error string `json:"error"`
}

func (s *Server) importMangaURLs(c *fiber.Ctx) error {
	if len(c.Body()) > 1<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "manga URL import exceeds the 1 MiB limit")
	}
	var request struct {
		Text string `json:"text"`
		Scan *bool  `json:"scan"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid manga URL import request")
	}
	fields := strings.Fields(request.Text)
	if len(fields) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "paste at least one manga URL")
	}
	if len(fields) > 500 {
		return fiber.NewError(fiber.StatusBadRequest, "at most 500 manga URLs can be imported at once")
	}
	bookmarks := make([]model.Bookmark, 0, len(fields))
	failures := make([]mangaURLImportFailure, 0)
	for _, field := range fields {
		candidate := strings.TrimFunc(field, func(r rune) bool {
			return txt.IsPunct(r) && r != ':' && r != '/' && r != '?' && r != '#' && r != '&' && r != '='
		})
		bookmark, err := domain.BookmarkFromURL(candidate)
		if err != nil {
			failures = append(failures, mangaURLImportFailure{URL: candidate, Error: err.Error()})
			continue
		}
		deleted, found, err := s.store.GetDeletedTitle(c.Context(), bookmark.Connector, bookmark.MangaID)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if found {
			failures = append(failures, mangaURLImportFailure{URL: candidate, Error: deleted.WarningAt(time.Now().UTC())})
			continue
		}
		bookmarks = append(bookmarks, bookmark)
	}
	added, err := s.store.AddBookmarks(c.Context(), bookmarks)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	scanStarted := false
	shouldScan := request.Scan == nil || *request.Scan
	if added > 0 && shouldScan {
		started, startErr := s.scanner.Start()
		scanStarted = started && startErr == nil
		if startErr != nil {
			failures = append(failures, mangaURLImportFailure{Error: "bookmark saved; automatic scan did not start: " + startErr.Error()})
		}
	}
	return c.JSON(fiber.Map{
		"requested": len(fields), "recognized": len(bookmarks), "added": added,
		"skipped": len(bookmarks) - added, "invalid": failures, "scanStarted": scanStarted,
	})
}

func (s *Server) restoreDeletedBookmark(c *fiber.Ctx) error {
	if len(c.Body()) > 4096 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "restore request exceeds the 4 KiB limit")
	}
	var request struct {
		Connector string `json:"connector"`
		MangaID   string `json:"mangaId"`
		Reason    string `json:"reason"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid restore request")
	}
	request.Connector = strings.ToLower(strings.TrimSpace(request.Connector))
	request.MangaID = strings.TrimSpace(request.MangaID)
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Connector == "" || request.MangaID == "" || request.Reason == "" || len(request.Reason) > 1000 {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and a 1–1000 character restore reason are required")
	}
	connectorName := request.Connector
	for _, source := range domain.AvailableSources() {
		if source.ID == request.Connector {
			connectorName = source.Name
			break
		}
	}
	bookmark, err := s.store.RestoreDeletedBookmark(c.Context(), request.Connector, request.MangaID, connectorName, request.Reason)
	if errors.Is(err, model.ErrNoActiveDeletedTitle) {
		return fiber.NewError(fiber.StatusNotFound, err.Error())
	}
	if errors.Is(err, model.ErrDeletedTitleHasData) {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"restored": true, "bookmark": bookmark})
}
