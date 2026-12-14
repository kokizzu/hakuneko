package domain

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// MangaDex documents a minimum global allowance of five API requests per
	// second per IP. Stay below that floor to leave room for other clients on
	// the same connection.
	mangaDexAPIRequestInterval        = 250 * time.Millisecond
	mangaDexRateLimitFallbackCooldown = time.Minute
)

var sharedMangaDexRequestLimiter = newMangaDexRequestLimiter(mangaDexAPIRequestInterval)

type mangaDexRequestLimiter struct {
	mu            sync.Mutex
	interval      time.Duration
	nextRequestAt time.Time
	blockedUntil  time.Time
}

func newMangaDexRequestLimiter(interval time.Duration) *mangaDexRequestLimiter {
	if interval < 0 {
		interval = 0
	}
	return &mangaDexRequestLimiter{interval: interval}
}

func (limiter *mangaDexRequestLimiter) wait(ctx context.Context) error {
	if limiter == nil {
		return nil
	}
	for {
		limiter.mu.Lock()
		now := time.Now()
		allowedAt := limiter.nextRequestAt
		if limiter.blockedUntil.After(allowedAt) {
			allowedAt = limiter.blockedUntil
		}
		if !allowedAt.After(now) {
			limiter.nextRequestAt = now.Add(limiter.interval)
			limiter.mu.Unlock()
			return nil
		}
		delay := allowedAt.Sub(now)
		limiter.mu.Unlock()

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (limiter *mangaDexRequestLimiter) observeRateLimit(statusCode int, headers http.Header, now time.Time) {
	if limiter == nil || statusCode != http.StatusTooManyRequests {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	until := mangaDexRateLimitUntil(headers, now)
	limiter.mu.Lock()
	if until.After(limiter.blockedUntil) {
		limiter.blockedUntil = until
	}
	limiter.mu.Unlock()
}

func mangaDexRateLimitUntil(headers http.Header, now time.Time) time.Time {
	return upstreamRateLimitUntil(headers, now, mangaDexRateLimitFallbackCooldown)
}

type mangaDexRateLimitTransport struct {
	base    http.RoundTripper
	limiter *mangaDexRequestLimiter
}

func newMangaDexRateLimitTransport(base http.RoundTripper, limiter *mangaDexRequestLimiter) *mangaDexRateLimitTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &mangaDexRateLimitTransport{base: base, limiter: limiter}
}

func (transport *mangaDexRateLimitTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL == nil || !isMangaDexAPIHost(request.URL.Hostname()) {
		return transport.base.RoundTrip(request)
	}
	if err := transport.limiter.wait(request.Context()); err != nil {
		return nil, err
	}
	response, err := transport.base.RoundTrip(request)
	if err == nil && response != nil {
		transport.limiter.observeRateLimit(response.StatusCode, response.Header, time.Now())
	}
	return response, err
}

func isMangaDexAPIHost(host string) bool {
	return strings.EqualFold(host, "api.mangadex.org") || strings.EqualFold(host, "api.mangadex.dev")
}

func newMangaDexRateLimitedClient(timeout time.Duration, jar http.CookieJar) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Jar:     jar,
		Transport: newUpstreamRateLimitTransport(
			newMangaDexRateLimitTransport(http.DefaultTransport, sharedMangaDexRequestLimiter),
			sharedUpstreamRateLimitRegistry,
		),
	}
}
