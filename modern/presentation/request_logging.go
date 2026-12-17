package presentation

import (
	"io"

	"github.com/gofiber/fiber/v2"
	fiberlogger "github.com/gofiber/fiber/v2/middleware/logger"
)

// requestLoggingMiddleware uses the same compact request format as indexer.
// The ${path} tag records only the path and deliberately excludes query values.
func requestLoggingMiddleware(output io.Writer) fiber.Handler {
	return fiberlogger.New(fiberlogger.Config{
		Output:        output,
		DisableColors: true,
	})
}
