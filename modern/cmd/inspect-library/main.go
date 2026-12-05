package main

import (
	"context"
	"encoding/json"
	"log"
	"os"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/model"
)

type inspectionReport struct {
	Summary         model.Summary          `json:"summary"`
	Queue           model.ChapterQueueCounts `json:"queue"`
	ActiveDownload  *model.ChapterQueueItem `json:"activeDownload"`
}

func main() {
	cfg, err := conf.Load()
	if err != nil {
		log.Fatal(err)
	}
	store, err := model.Open(cfg.DatabasePath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	summary, err := store.Summary(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	queue, err := store.QueueCounts(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	active, found, err := store.CurrentDownloadingChapter(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	report := inspectionReport{Summary: summary, Queue: queue}
	if found {
		report.ActiveDownload = &active
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		log.Fatal(err)
	}
}
