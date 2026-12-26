package presentation

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	fiberlogger "github.com/gofiber/fiber/v2/middleware/logger"
)

const pollRequestSummaryInterval = 5 * time.Minute

// requestLoggingMiddleware uses the same compact request format as indexer.
// The ${path} tag records only the path and deliberately excludes query values.
func requestLoggingMiddleware(output io.Writer) fiber.Handler {
	return fiberlogger.New(fiberlogger.Config{
		Output:        output,
		DisableColors: true,
		Next: func(c *fiber.Ctx) bool {
			return isPollSummaryPath(c.Path())
		},
	})
}

func isPollSummaryPath(path string) bool {
	return path == "/api/status" || path == "/api/queue"
}

type pollRequestStats struct {
	requests uint64
	total    time.Duration
	max      time.Duration
	statuses map[int]uint64
}

type pollRequestSummary struct {
	output    io.Writer
	interval  time.Duration
	startedAt time.Time
	mu        sync.Mutex
	byPath    map[string]*pollRequestStats
}

func newPollRequestSummary(output io.Writer, interval time.Duration) *pollRequestSummary {
	if output == nil {
		output = os.Stdout
	}
	if interval <= 0 {
		interval = pollRequestSummaryInterval
	}
	return &pollRequestSummary{
		output:    output,
		interval:  interval,
		startedAt: time.Now(),
		byPath:    make(map[string]*pollRequestStats),
	}
}

func pollRequestSummaryMiddleware(output io.Writer) fiber.Handler {
	summary := newPollRequestSummary(output, pollRequestSummaryInterval)
	return func(c *fiber.Ctx) error {
		path := c.Path()
		if !isPollSummaryPath(path) {
			return c.Next()
		}
		started := time.Now()
		err := c.Next()
		status := c.Response().StatusCode()
		if err != nil {
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				status = fiberErr.Code
			} else {
				status = fiber.StatusInternalServerError
			}
		}
		summary.record(path, status, time.Since(started), time.Now())
		return err
	}
}

func (s *pollRequestSummary) record(path string, status int, duration time.Duration, now time.Time) {
	// Fiber may back c.Path() with its reusable request buffer. This map outlives
	// the request, so keep an owned string as the map key.
	path = strings.Clone(path)
	s.mu.Lock()
	var recap string
	if now.Sub(s.startedAt) >= s.interval {
		if len(s.byPath) > 0 {
			recap = s.formatLocked(now)
		}
		s.startedAt = now
		s.byPath = make(map[string]*pollRequestStats)
	}
	stats := s.byPath[path]
	if stats == nil {
		stats = &pollRequestStats{statuses: make(map[int]uint64)}
		s.byPath[path] = stats
	}
	stats.requests++
	stats.total += duration
	if duration > stats.max {
		stats.max = duration
	}
	stats.statuses[status]++
	s.mu.Unlock()

	if recap != "" {
		_, _ = io.WriteString(s.output, recap)
	}
}

func (s *pollRequestSummary) formatLocked(now time.Time) string {
	paths := make([]string, 0, len(s.byPath))
	for path := range s.byPath {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	parts := make([]string, 0, len(paths))
	for _, path := range paths {
		stats := s.byPath[path]
		statuses := make([]int, 0, len(stats.statuses))
		for status := range stats.statuses {
			statuses = append(statuses, status)
		}
		sort.Ints(statuses)
		statusParts := make([]string, 0, len(statuses))
		for _, status := range statuses {
			statusParts = append(statusParts, fmt.Sprintf("%d=%d", status, stats.statuses[status]))
		}
		average := time.Duration(0)
		if stats.requests > 0 {
			average = stats.total / time.Duration(stats.requests)
		}
		parts = append(parts, fmt.Sprintf("%s requests=%d status={%s} avg=%s max=%s", path, stats.requests, strings.Join(statusParts, ","), average.Round(time.Millisecond), stats.max.Round(time.Millisecond)))
	}
	return fmt.Sprintf("%s | API poll recap | window=%s | %s\n", now.Format("2006-01-02 15:04:05"), now.Sub(s.startedAt).Round(time.Second), strings.Join(parts, " | "))
}
