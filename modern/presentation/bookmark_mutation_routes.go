package presentation

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/model"
)

func (s *Server) previewBookmarkRemoval(c *fiber.Ctx) error {
	connector, mangaID := c.Query("connector"), c.Query("mangaId")
	if connector == "" || mangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
	defer cancel()
	bookmark, paths, err := s.scanner.PreviewBookmarkRemoval(ctx, connector, mangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	return c.JSON(fiber.Map{
		"connector": bookmark.Connector,
		"mangaId":   bookmark.MangaID,
		"title":     bookmark.Title,
		"files":     paths,
	})
}

func (s *Server) linkBookmarkSource(c *fiber.Ctx) error {
	if len(c.Body()) > 16<<10 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "canonical source link request exceeds the 16 KiB limit")
	}
	var request struct {
		SourceConnector string `json:"sourceConnector"`
		SourceMangaID   string `json:"sourceMangaId"`
		TargetConnector string `json:"targetConnector"`
		TargetMangaID   string `json:"targetMangaId"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid canonical source link request")
	}
	if strings.TrimSpace(request.SourceConnector) == "" || strings.TrimSpace(request.SourceMangaID) == "" || strings.TrimSpace(request.TargetConnector) == "" || strings.TrimSpace(request.TargetMangaID) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "source and target connector and mangaId are required")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 10*time.Second)
	defer cancel()
	canonical, err := s.store.LinkCanonicalTitleSource(ctx, request.SourceConnector, request.SourceMangaID, request.TargetConnector, request.TargetMangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "source or target bookmark was not found")
	}
	if errors.Is(err, model.ErrCanonicalTitleSourceActive) || errors.Is(err, model.ErrCanonicalTitleSourceHasData) {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"linked": true, "canonicalTitle": canonical})
}

func (s *Server) removeBookmark(c *fiber.Ctx) error {
	if len(c.Body()) > 2<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "bookmark removal request exceeds the 2 MiB limit")
	}
	var request struct {
		Connector     string   `json:"connector"`
		MangaID       string   `json:"mangaId"`
		Reason        string   `json:"reason"`
		ExpectedFiles []string `json:"expectedFiles"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid bookmark removal request")
	}
	if request.Connector == "" || request.MangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Reason == "" {
		return fiber.NewError(fiber.StatusBadRequest, "a reason is required before deleting a bookmark")
	}
	if len(request.Reason) > 1000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "deletion reason must be 1000 characters or fewer")
	}
	if len(request.ExpectedFiles) > 10000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "a single title cannot remove more than 10000 chapter files")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Minute)
	defer cancel()
	deleted, cleanupErrors, err := s.scanner.RemoveBookmarkWithReason(ctx, request.Connector, request.MangaID, request.ExpectedFiles, request.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	s.invalidateDownloadUsage()
	return c.JSON(fiber.Map{
		"deleted":         true,
		"title":           deleted.Title,
		"deletedAt":       deleted.DeletedAt,
		"reason":          deleted.Reason,
		"wasRead":         deleted.WasRead,
		"warning":         deleted.WarningAt(time.Now().UTC()),
		"deletedChapters": deleted.DownloadedChapters,
		"cleanupErrors":   cleanupErrors,
	})
}

func (s *Server) detachBookmark(c *fiber.Ctx) error {
	if len(c.Body()) > 2<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "bookmark detach request exceeds the 2 MiB limit")
	}
	var request struct {
		Connector     string   `json:"connector"`
		MangaID       string   `json:"mangaId"`
		Reason        string   `json:"reason"`
		ExpectedFiles []string `json:"expectedFiles"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid bookmark detach request")
	}
	if request.Connector == "" || request.MangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Reason == "" {
		return fiber.NewError(fiber.StatusBadRequest, "a reason is required before detaching a bookmark")
	}
	if len(request.Reason) > 1000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "detach reason must be 1000 characters or fewer")
	}
	if len(request.ExpectedFiles) > 10000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "a single title cannot detach more than 10000 chapter files")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Minute)
	defer cancel()
	deleted, preservedFiles, err := s.scanner.DetachBookmarkWithReason(ctx, request.Connector, request.MangaID, request.ExpectedFiles, request.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	s.invalidateDownloadUsage()
	return c.JSON(fiber.Map{
		"detached":          true,
		"title":             deleted.Title,
		"deletedAt":         deleted.DeletedAt,
		"reason":            deleted.Reason,
		"warning":           deleted.WarningAt(time.Now().UTC()),
		"wasRead":           deleted.WasRead,
		"lastReadChapter":   deleted.LastReadChapter,
		"lastReadStatus":    deleted.LastReadStatus,
		"lastReadPage":      deleted.LastReadPage,
		"lastReadAt":        deleted.LastReadAt,
		"preservedChapters": deleted.DownloadedChapters,
		"preservedFiles":    preservedFiles,
	})
}

func (s *Server) deleteBookmarkDownloads(c *fiber.Ctx) error {
	if len(c.Body()) > 2<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "download deletion request exceeds the 2 MiB limit")
	}
	var request struct {
		Connector     string   `json:"connector"`
		MangaID       string   `json:"mangaId"`
		ExpectedFiles []string `json:"expectedFiles"`
	}
	if err := c.BodyParser(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid download deletion request")
	}
	if request.Connector == "" || request.MangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	if len(request.ExpectedFiles) > 10000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "a single title cannot remove more than 10000 chapter files")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Minute)
	defer cancel()
	count, cleanupErrors, err := s.scanner.DeleteBookmarkDownloads(ctx, request.Connector, request.MangaID, request.ExpectedFiles)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	s.invalidateDownloadUsage()
	return c.JSON(fiber.Map{
		"deleted":         true,
		"deletedChapters": count,
		"cleanupErrors":   cleanupErrors,
		"message":         "Downloaded files removed. This bookmark stays active, so the automatic scanner may download missing chapters again.",
	})
}

func (s *Server) deleteSelectedBookmarkDownloads(c *fiber.Ctx) error {
	if len(c.Body()) > 2<<20 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "selected download deletion request exceeds the 2 MiB limit")
	}
	var request struct {
		Connector     string   `json:"connector"`
		MangaID       string   `json:"mangaId"`
		ExpectedFiles []string `json:"expectedFiles"`
		Reason        string   `json:"reason"`
	}
	if err := c.BodyParser(&request); err != nil || request.Connector == "" || request.MangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	if len(request.ExpectedFiles) == 0 || len(request.ExpectedFiles) > 10000 {
		return fiber.NewError(fiber.StatusBadRequest, "expectedFiles must contain between 1 and 10000 reviewed paths")
	}
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Reason == "" {
		return fiber.NewError(fiber.StatusBadRequest, "a reason is required to keep deleted chapters out of automatic scans")
	}
	if len(request.Reason) > 1000 {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "reason must be 1000 characters or fewer")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 2*time.Minute)
	defer cancel()
	count, cleanupErrors, err := s.scanner.DeleteDownloadedChapterFiles(ctx, request.Connector, request.MangaID, request.ExpectedFiles, request.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusConflict, err.Error())
	}
	s.invalidateDownloadUsage()
	return c.JSON(fiber.Map{
		"deleted":         true,
		"deletedChapters": count,
		"cleanupErrors":   cleanupErrors,
		"reason":          request.Reason,
	})
}
