package main

import (
	"testing"
	"time"
)

func TestConnectorCheckTimeoutDefaultsAndOverride(t *testing.T) {
	tests := []struct {
		name          string
		bookmarkLimit int
		configured    string
		want          time.Duration
		wantErr       bool
	}{
		{name: "unlimited default", want: 45 * time.Second},
		{name: "sample default", bookmarkLimit: 1, want: 12 * time.Second},
		{name: "sample override", bookmarkLimit: 1, configured: "45", want: 45 * time.Second},
		{name: "invalid override", configured: "301", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := connectorCheckTimeout(test.bookmarkLimit, test.configured)
			if (err != nil) != test.wantErr {
				t.Fatalf("connectorCheckTimeout() error = %v, wantErr %t", err, test.wantErr)
			}
			if err == nil && got != test.want {
				t.Fatalf("connectorCheckTimeout() = %s, want %s", got, test.want)
			}
		})
	}
}
