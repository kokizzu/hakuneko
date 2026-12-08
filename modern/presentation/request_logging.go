package presentation

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v2"
)

const slowRequestThreshold = 200 * time.Millisecond

func requestLoggingMiddleware(logger *slog.Logger) fiber.Handler {
	if logger == nil {
		logger = slog.Default()
	}

	return func(c *fiber.Ctx) error {
		started := time.Now()
		err := c.Next()
		elapsed := time.Since(started)
		status := c.Response().StatusCode()
		if err != nil {
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				status = fiberErr.Code
			} else {
				status = http.StatusInternalServerError
			}
		}

		path := c.Route().Path
		if path == "" {
			path = c.Path()
		}
		attributes := []any{
			"method", c.Method(),
			"path", path,
			"status", status,
			"duration", elapsed,
			"duration_ms", float64(elapsed) / float64(time.Millisecond),
		}
		switch {
		case status >= http.StatusInternalServerError:
			logger.Error("HTTP request", attributes...)
		case status >= http.StatusBadRequest:
			logger.Warn("HTTP request", attributes...)
		case elapsed >= slowRequestThreshold:
			logger.Warn("slow HTTP request", attributes...)
		default:
			logger.Info("HTTP request", attributes...)
		}
		return err
	}
}
