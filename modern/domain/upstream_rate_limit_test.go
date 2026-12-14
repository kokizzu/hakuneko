package domain

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type upstreamRateLimitRoundTripFunc func(*http.Request) (*http.Response, error)

func (f upstreamRateLimitRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestUpstreamRateLimitTransportShares429CooldownAcrossClients(t *testing.T) {
	registry := newUpstreamRateLimitRegistry(40 * time.Millisecond)
	var calls atomic.Int32
	base := upstreamRateLimitRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		status := http.StatusOK
		if calls.Add(1) == 1 {
			status = http.StatusTooManyRequests
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: request}, nil
	})
	first := &http.Client{Transport: newUpstreamRateLimitTransport(base, registry)}
	second := &http.Client{Transport: newUpstreamRateLimitTransport(base, registry)}

	response, err := first.Get("https://reader.example/chapter/1")
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("first status = %d, want 429", response.StatusCode)
	}
	_ = response.Body.Close()

	started := time.Now()
	response, err = second.Get("https://reader.example/chapter/2")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if elapsed := time.Since(started); elapsed < 30*time.Millisecond {
		t.Fatalf("second request started after %s; want shared 429 cooldown", elapsed)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("second status = %d, want 200", response.StatusCode)
	}
}

func TestUpstreamRateLimitTransportDoesNotThrottleDifferentHosts(t *testing.T) {
	registry := newUpstreamRateLimitRegistry(100 * time.Millisecond)
	var calls atomic.Int32
	base := upstreamRateLimitRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		status := http.StatusOK
		if request.URL.Hostname() == "limited.example" && calls.Add(1) == 1 {
			status = http.StatusTooManyRequests
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: request}, nil
	})
	client := &http.Client{Transport: newUpstreamRateLimitTransport(base, registry)}

	response, err := client.Get("https://limited.example/chapter/1")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()

	started := time.Now()
	response, err = client.Get("https://other.example/chapter/1")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if elapsed := time.Since(started); elapsed >= 50*time.Millisecond {
		t.Fatalf("different host was delayed for %s", elapsed)
	}
}

func TestUpstreamRateLimitTransportWaitCanBeCanceled(t *testing.T) {
	registry := newUpstreamRateLimitRegistry(time.Second)
	limiter := registry.forHost("limited.example")
	limiter.blockedUntil = time.Now().Add(time.Second)
	transport := newUpstreamRateLimitTransport(upstreamRateLimitRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: request}, nil
	}), registry)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://limited.example/chapter/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, err = transport.RoundTrip(request)
	if err == nil {
		t.Fatal("RoundTrip succeeded; want cancellation during cooldown")
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("canceled cooldown returned after %s", elapsed)
	}
}
