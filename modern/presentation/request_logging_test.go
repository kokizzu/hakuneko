package presentation

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/gofiber/fiber/v2"
)

func TestRequestLoggingMiddlewareUsesIndexerStyleFieldsWithoutQuery(t *testing.T) {
	var output bytes.Buffer
	app := fiber.New()
	app.Use(requestLoggingMiddleware(&output))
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

	line := strings.TrimSpace(output.String())
	for _, want := range []string{" | 204 |", " | GET |", " | /items/42 |"} {
		if !strings.Contains(line, want) {
			t.Errorf("request log %q does not contain %q", line, want)
		}
	}
	if strings.Contains(line, "token=secret") || strings.Contains(line, "?token=") {
		t.Errorf("request log leaked the query string: %q", line)
	}
	if strings.Count(line, " | ") < 5 {
		t.Errorf("request log %q does not have the expected time/status/latency/IP/method/path fields", line)
	}
}

func TestPollRequestSummaryClonesPathBeforeStoring(t *testing.T) {
	var output bytes.Buffer
	now := time.Date(2026, 12, 26, 16, 40, 0, 0, time.Local)
	summary := newPollRequestSummary(&output, time.Second)
	summary.startedAt = now

	pathBytes := []byte("/api/status")
	path := unsafe.String(&pathBytes[0], len(pathBytes))
	summary.record(path, fiber.StatusOK, 10*time.Millisecond, now)
	copy(pathBytes, "/api/nope12")

	summary.record("/api/queue", fiber.StatusOK, 20*time.Millisecond, now.Add(time.Second))
	if got := output.String(); !strings.Contains(got, "/api/status requests=1") {
		t.Fatalf("summary after request path storage reuse = %q, want original stable path", got)
	}
}

func TestRequestLoggingMiddlewareUsesEffectiveErrorStatus(t *testing.T) {
	var output bytes.Buffer
	app := fiber.New()
	app.Use(requestLoggingMiddleware(&output))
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
	if line := output.String(); !strings.Contains(line, " | 404 |") {
		t.Errorf("request log %q does not contain effective error status 404", line)
	}
}

func TestServerAppWritesRequestsThroughItsHTTPLogOutput(t *testing.T) {
	var output bytes.Buffer
	server := New(nil, nil, nil, t.TempDir(), "", "")
	server.httpLogOutput = &output

	response, err := server.App().Test(httptest.NewRequest("GET", "/not-found?secret=value", nil))
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != fiber.StatusNotFound {
		t.Fatalf("response status = %d, want %d", response.StatusCode, fiber.StatusNotFound)
	}
	line := output.String()
	for _, want := range []string{" | 404 |", " | GET |", " | /not-found |"} {
		if !strings.Contains(line, want) {
			t.Errorf("request log %q does not contain %q", line, want)
		}
	}
	if strings.Contains(line, "secret=value") {
		t.Errorf("request log leaked the query string: %q", line)
	}
}
