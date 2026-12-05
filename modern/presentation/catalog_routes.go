package presentation

import (
	"context"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func (s *Server) getCatalog(c *fiber.Ctx) error {
	connector, query := strings.TrimSpace(c.Query("connector")), strings.TrimSpace(c.Query("q"))
	if connector == "" || query == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and q are required")
	}
	if len(query) > 200 {
		return fiber.NewError(fiber.StatusBadRequest, "catalog query is limited to 200 characters")
	}
	page := c.QueryInt("page", 1)
	if page < 1 {
		page = 1
	}
	limit := c.QueryInt("limit", 50)
	if limit < 1 || limit > 100 {
		limit = 50
	}
	items, total, syncedAt, err := s.store.ListSourceCatalog(c.Context(), connector, query, limit, (page-1)*limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	var syncValue any
	if !syncedAt.IsZero() {
		syncValue = syncedAt
	} else {
		syncValue = ""
	}
	return c.JSON(fiber.Map{"connector": connector, "query": query, "items": items, "total": total, "page": page, "limit": limit, "syncedAt": syncValue})
}

func (s *Server) syncCatalog(c *fiber.Ctx) error {
	if len(c.Body()) > 4096 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "catalog sync request exceeds the 4 KiB limit")
	}
	var request struct {
		Connector string `json:"connector"`
		Query     string `json:"query"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid source catalog sync request")
	}
	request.Connector = strings.ToLower(strings.TrimSpace(request.Connector))
	request.Query = strings.TrimSpace(strings.Join(strings.Fields(request.Query), " "))
	if request.Connector == "" || request.Query == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and query are required")
	}
	if len(request.Query) > 200 {
		return fiber.NewError(fiber.StatusBadRequest, "catalog query is limited to 200 characters")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 60*time.Second)
	defer cancel()
	results, err := domain.SearchMangaCatalog(ctx, request.Connector, request.Query)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	items := make([]model.CachedManga, 0, len(results))
	for _, item := range results {
		items = append(items, model.CachedManga{ID: item.ID, Title: item.Title, URL: item.URL})
	}
	if err := s.store.ReplaceSourceCatalog(ctx, request.Connector, request.Query, items); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"connector": request.Connector, "query": request.Query, "items": items, "total": len(items), "syncedAt": time.Now().UTC()})
}
