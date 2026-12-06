package main

import (
	"testing"

	"github.com/kokizzu/hakuneko-modern/model"
)

func TestSummarizeQueueFailuresUsesStableCategories(t *testing.T) {
	groups := []model.ChapterQueueFailureGroup{
		{Connector: "alpha", Error: "no page images found for Chapter 1", Count: 2},
		{Connector: "alpha", Error: "list pages for Chapter 2: no page images found", Count: 3},
		{Connector: "beta", Error: "tls: certificate signed by unknown authority", Count: 1},
	}
	got := summarizeQueueFailures(groups)
	if len(got) != 2 {
		t.Fatalf("summaries = %+v; want two connector/category groups", got)
	}
	if got[0].Connector != "alpha" || got[0].Category != "no page images found" || got[0].Count != 5 {
		t.Fatalf("first summary = %+v; want alpha/no page images found/5", got[0])
	}
	if got[1].Connector != "beta" || got[1].Category != "tls: certificate signed by unknown authority" || got[1].Count != 1 {
		t.Fatalf("second summary = %+v; want beta/TLS error/1", got[1])
	}
}
