package presentation

import (
	"strings"

	"github.com/gofiber/fiber/v2"
)

func (s *Server) skipQueueItems(c *fiber.Ctx) error {
	if len(c.Body()) > 2<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "queue skip request exceeds the 2 MiB limit")
	}
	var request struct {
		Connector  string   `json:"connector"`
		MangaID    string   `json:"mangaId"`
		ChapterIDs []string `json:"chapterIds"`
		Reason     string   `json:"reason"`
	}
	if err := c.BodyParser(&request); err != nil || strings.TrimSpace(request.Connector) == "" || strings.TrimSpace(request.MangaID) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector, mangaId, and chapterIds are required")
	}
	if len(request.ChapterIDs) == 0 || len(request.ChapterIDs) > 1000 {
		return fiber.NewError(fiber.StatusBadRequest, "chapterIds must contain between 1 and 1000 chapter IDs")
	}
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Reason == "" {
		return fiber.NewError(fiber.StatusBadRequest, "a reason is required to skip queued chapters")
	}
	if len(request.Reason) > 1000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "queue skip reason must be 1000 characters or fewer")
	}
	skipped, err := s.store.SkipQueuedChapters(c.Context(), request.Connector, request.MangaID, request.ChapterIDs, request.Reason)
	if err != nil {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	return c.JSON(fiber.Map{"skipped": skipped, "unchanged": len(request.ChapterIDs) - skipped})
}
