package presentation

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func TestRequestLoggingMiddlewareLogsRouteStatusAndDuration(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	app := fiber.New()
	app.Use(requestLoggingMiddleware(logger))
	app.Get("/items/:id", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusNoContent)
	})

	response, err := app.Test(httptest.NewRequest("GET", "/items/42?token=secret", nil))
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != fiber.StatusNoContent {
		t.Fatalf("response status = %d, want %d", response.StatusCode, fiber.StatusNoContent)
	}

	logLine := output.String()
	for _, want := range []string{"HTTP request", "method=GET", "path=/items/:id", "status=204", "duration_ms="} {
		if !strings.Contains(logLine, want) {
			t.Errorf("request log %q does not contain %q", logLine, want)
		}
	}
	if strings.Contains(logLine, "token=secret") {
		t.Errorf("request log leaked the query string: %q", logLine)
	}
}

func TestRequestLoggingMiddlewareLogsFiberErrorStatus(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	app := fiber.New()
	app.Use(requestLoggingMiddleware(logger))
	app.Get("/missing", func(c *fiber.Ctx) error {
		return fiber.NewError(fiber.StatusNotFound, "not found")
	})

	response, err := app.Test(httptest.NewRequest("GET", "/missing", nil))
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != fiber.StatusNotFound {
		t.Fatalf("response status = %d, want %d", response.StatusCode, fiber.StatusNotFound)
	}
	if logLine := output.String(); !strings.Contains(logLine, "status=404") {
		t.Errorf("request log %q does not contain effective error status 404", logLine)
	}
}

func TestServerAppWritesRequestsThroughItsLogger(t *testing.T) {
	var output bytes.Buffer
	server := New(nil, nil, nil, t.TempDir(), "", "")
	server.logger = slog.New(slog.NewTextHandler(&output, nil))

	response, err := server.App().Test(httptest.NewRequest("GET", "/not-found?secret=value", nil))
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != fiber.StatusNotFound {
		t.Fatalf("response status = %d, want %d", response.StatusCode, fiber.StatusNotFound)
	}
	logLine := output.String()
	for _, want := range []string{"HTTP request", "method=GET", "status=404", "duration_ms="} {
		if !strings.Contains(logLine, want) {
			t.Errorf("request log %q does not contain %q", logLine, want)
		}
	}
	if strings.Contains(logLine, "secret=value") {
		t.Errorf("request log leaked the query string: %q", logLine)
	}
}

func TestRequestLoggingMiddlewareWarnsForSlowRequests(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	app := fiber.New()
	app.Use(requestLoggingMiddleware(logger))
	app.Get("/slow", func(c *fiber.Ctx) error {
		time.Sleep(slowRequestThreshold + 50*time.Millisecond)
		return c.SendStatus(fiber.StatusNoContent)
	})

	response, err := app.Test(httptest.NewRequest("GET", "/slow", nil))
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != fiber.StatusNoContent {
		t.Fatalf("response status = %d, want %d", response.StatusCode, fiber.StatusNoContent)
	}
	if logLine := output.String(); !strings.Contains(logLine, "slow HTTP request") {
		t.Errorf("request log %q did not identify the slow request", logLine)
	}
}
