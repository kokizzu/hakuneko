package domain

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchJSONExplainsHTMLVerificationResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>Browser verification</title></head><body>Verification failed</body></html>`)
	}))
	defer server.Close()

	var response struct {
		Data []string `json:"data"`
	}
	err := fetchJSON(context.Background(), server.Client(), server.URL, "", &response)
	if err == nil {
		t.Fatal("fetchJSON accepted an HTML verification page")
	}
	for _, expected := range []string{"HTML page instead of JSON", "browser verification"} {
		if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(expected)) {
			t.Errorf("fetchJSON error %q does not contain %q", err, expected)
		}
	}
}

func TestFetchJSONPreservesMalformedJSONError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `not-json`)
	}))
	defer server.Close()

	var response struct {
		Data []string `json:"data"`
	}
	err := fetchJSON(context.Background(), server.Client(), server.URL, "", &response)
	if err == nil || !strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("fetchJSON error = %v, want malformed JSON decoding error", err)
	}
}
