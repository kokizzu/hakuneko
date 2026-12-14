package domain

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const upstreamRateLimitFallbackCooldown = time.Minute

var sharedUpstreamRateLimitRegistry = newUpstreamRateLimitRegistry(upstreamRateLimitFallbackCooldown)

type upstreamRateLimitRegistry struct {
	mu               sync.Mutex
	hosts            map[string]*upstreamHostRateLimit
	fallbackCooldown time.Duration
}

type upstreamHostRateLimit struct {
	gate         chan struct{}
	mu           sync.Mutex
	blockedUntil time.Time
}

type upstreamRateLimitTransport struct {
	base     http.RoundTripper
	registry *upstreamRateLimitRegistry
}

func newUpstreamRateLimitRegistry(fallbackCooldown time.Duration) *upstreamRateLimitRegistry {
	if fallbackCooldown <= 0 {
		fallbackCooldown = upstreamRateLimitFallbackCooldown
	}
	return &upstreamRateLimitRegistry{
		hosts:            make(map[string]*upstreamHostRateLimit),
		fallbackCooldown: fallbackCooldown,
	}
}

func (registry *upstreamRateLimitRegistry) forHost(host string) *upstreamHostRateLimit {
	key := strings.ToLower(strings.TrimSpace(host))
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if limiter := registry.hosts[key]; limiter != nil {
		return limiter
	}
	limiter := &upstreamHostRateLimit{gate: make(chan struct{}, 1)}
	limiter.gate <- struct{}{}
	registry.hosts[key] = limiter
	return limiter
}

func (limiter *upstreamHostRateLimit) acquire(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-limiter.gate:
	}
	for {
		limiter.mu.Lock()
		blockedUntil := limiter.blockedUntil
		limiter.mu.Unlock()
		delay := time.Until(blockedUntil)
		if delay <= 0 {
			return nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			limiter.release()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (limiter *upstreamHostRateLimit) release() {
	limiter.gate <- struct{}{}
}

func (limiter *upstreamHostRateLimit) observe(statusCode int, headers http.Header, now time.Time, fallback time.Duration) {
	if limiter == nil || statusCode != http.StatusTooManyRequests {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	until := upstreamRateLimitUntil(headers, now, fallback)
	limiter.mu.Lock()
	if until.After(limiter.blockedUntil) {
		limiter.blockedUntil = until
	}
	limiter.mu.Unlock()
}

func upstreamRateLimitUntil(headers http.Header, now time.Time, fallback time.Duration) time.Time {
	if fallback <= 0 {
		fallback = upstreamRateLimitFallbackCooldown
	}
	if headers == nil {
		return now.Add(fallback)
	}
	if reset := strings.TrimSpace(headers.Get("X-RateLimit-Retry-After")); reset != "" {
		if unixSeconds, err := strconv.ParseInt(reset, 10, 64); err == nil {
			until := time.Unix(unixSeconds, 0)
			if until.After(now) {
				return until
			}
		}
	}
	if retryAfter := strings.TrimSpace(headers.Get("Retry-After")); retryAfter != "" {
		if seconds, err := strconv.ParseInt(retryAfter, 10, 64); err == nil && seconds > 0 {
			if seconds > int64((1<<63-1)/int64(time.Second)) {
				return now.Add(time.Duration(1<<63 - 1))
			}
			duration := time.Duration(seconds) * time.Second
			until := now.Add(duration)
			if until.After(now) {
				return until
			}
		}
		if until, err := http.ParseTime(retryAfter); err == nil && until.After(now) {
			return until
		}
	}
	return now.Add(fallback)
}

func newUpstreamRateLimitTransport(base http.RoundTripper, registry *upstreamRateLimitRegistry) *upstreamRateLimitTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	if registry == nil {
		registry = sharedUpstreamRateLimitRegistry
	}
	return &upstreamRateLimitTransport{base: base, registry: registry}
}

func (transport *upstreamRateLimitTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL == nil || request.URL.Hostname() == "" {
		return transport.base.RoundTrip(request)
	}
	limiter := transport.registry.forHost(request.URL.Hostname())
	if err := limiter.acquire(request.Context()); err != nil {
		return nil, err
	}
	defer limiter.release()
	response, err := transport.base.RoundTrip(request)
	if err == nil && response != nil {
		limiter.observe(response.StatusCode, response.Header, time.Now(), transport.registry.fallbackCooldown)
	}
	return response, err
}

func newUpstreamRateLimitedClient(timeout time.Duration, jar http.CookieJar) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Jar:       jar,
		Transport: newUpstreamRateLimitTransport(http.DefaultTransport, sharedUpstreamRateLimitRegistry),
	}
}
