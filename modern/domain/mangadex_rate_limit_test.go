package domain

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type mangaDexRoundTripFunc func(*http.Request) (*http.Response, error)

func (f mangaDexRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestMangaDexRateLimitTransportSpacesAPIRequests(t *testing.T) {
	limiter := newMangaDexRequestLimiter(20 * time.Millisecond)
	var mu sync.Mutex
	var started []time.Time
	transport := newMangaDexRateLimitTransport(mangaDexRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		mu.Lock()
		started = append(started, time.Now())
		mu.Unlock()
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: request}, nil
	}), limiter)
	client := &http.Client{Transport: transport}

	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			response, err := client.Get("https://api.mangadex.org/chapter")
			if err != nil {
				t.Errorf("MangaDex request: %v", err)
				return
			}
			_ = response.Body.Close()
		}()
	}
	workers.Wait()

	if len(started) != 4 {
		t.Fatalf("started %d requests, want 4", len(started))
	}
	for index := 1; index < len(started); index++ {
		if elapsed := started[index].Sub(started[index-1]); elapsed < 15*time.Millisecond {
			t.Fatalf("requests %d and %d started only %s apart; want at least 15ms", index, index+1, elapsed)
		}
	}
}

func TestMangaDexRateLimitTransportHonorsSharedCooldown(t *testing.T) {
	limiter := newMangaDexRequestLimiter(0)
	limiter.blockedUntil = time.Now().Add(25 * time.Millisecond)
	started := time.Now()
	if err := limiter.wait(context.Background()); err != nil {
		t.Fatalf("wait for cooldown: %v", err)
	}
	if elapsed := time.Since(started); elapsed < 20*time.Millisecond {
		t.Fatalf("request began after %s; want it to honor the shared cooldown", elapsed)
	}
}

func TestMangaDexRateLimitTransportExtendsCooldownFromHeaders(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	limiter := newMangaDexRequestLimiter(0)
	target := now.Add(30 * time.Second)
	limiter.observeRateLimit(http.StatusTooManyRequests, http.Header{"X-Ratelimit-Retry-After": []string{fmt.Sprint(target.Unix())}}, now)
	if !limiter.blockedUntil.Equal(target) {
		t.Fatalf("X-RateLimit-Retry-After cooldown = %s, want %s", limiter.blockedUntil, target)
	}

	date := now.Add(45 * time.Second).UTC().Format(http.TimeFormat)
	limiter.observeRateLimit(http.StatusTooManyRequests, http.Header{"Retry-After": []string{date}}, now)
	if want := now.Add(45 * time.Second); !limiter.blockedUntil.Equal(want) {
		t.Fatalf("Retry-After date cooldown = %s, want %s", limiter.blockedUntil, want)
	}

	limiter.blockedUntil = time.Time{}
	limiter.observeRateLimit(http.StatusTooManyRequests, http.Header{"Retry-After": []string{"90"}}, now)
	if want := now.Add(90 * time.Second); !limiter.blockedUntil.Equal(want) {
		t.Fatalf("Retry-After seconds cooldown = %s, want %s", limiter.blockedUntil, want)
	}

	limiter.blockedUntil = time.Time{}
	limiter.observeRateLimit(http.StatusTooManyRequests, make(http.Header), now)
	if want := now.Add(mangaDexRateLimitFallbackCooldown); !limiter.blockedUntil.Equal(want) {
		t.Fatalf("missing-header cooldown = %s, want fallback %s", limiter.blockedUntil, want)
	}
}

func TestMangaDexRateLimitTransportDoesNotThrottleOtherHosts(t *testing.T) {
	limiter := newMangaDexRequestLimiter(time.Second)
	transport := newMangaDexRateLimitTransport(mangaDexRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: request}, nil
	}), limiter)
	client := &http.Client{Transport: transport}
	started := time.Now()
	response, err := client.Get("https://www.mangadex.org/")
	if err != nil {
		t.Fatalf("non-API request: %v", err)
	}
	_ = response.Body.Close()
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("non-API host was throttled for %s", elapsed)
	}
}
