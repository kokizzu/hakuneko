package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sort"
	"strings"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

type queueFailureSummary struct {
	Connector string `json:"connector"`
	Category  string `json:"category"`
	Count     int    `json:"count"`
}

type inspectionReport struct {
	Summary        model.Summary            `json:"summary"`
	Queue          model.ChapterQueueCounts `json:"queue"`
	QueueFailures  []queueFailureSummary    `json:"queueFailures"`
	ActiveDownload *model.ChapterQueueItem  `json:"activeDownload"`
	NHentai        nhentaiAudit             `json:"nhentaiMetadataAudit"`
}

type nhentaiAudit struct {
	Bookmarks                int `json:"bookmarks"`
	PlaceholderTitles        int `json:"placeholderTitles"`
	CachedChapters           int `json:"cachedChapters"`
	NonOneshotCachedChapters int `json:"nonOneshotCachedChapters"`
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
	queueFailureGroups, err := store.FailedQueueErrors(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	queueFailures := summarizeQueueFailures(queueFailureGroups)
	active, found, err := store.CurrentDownloadingChapter(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	nhentaiBookmarks := make([]model.Bookmark, 0)
	totalNHentaiBookmarks := 0
	for offset := 0; ; offset += 500 {
		page, total, err := store.ListBookmarks(context.Background(), "", "nhentai", 500, offset)
		if err != nil {
			log.Fatal(err)
		}
		if offset == 0 {
			totalNHentaiBookmarks = total
		}
		nhentaiBookmarks = append(nhentaiBookmarks, page...)
		if len(page) == 0 || offset+len(page) >= total {
			break
		}
	}
	nhentaiCache, err := store.ListCachedBookmarkChapters(context.Background(), "", "nhentai")
	if err != nil {
		log.Fatal(err)
	}
	nhentai := nhentaiAudit{Bookmarks: totalNHentaiBookmarks, CachedChapters: len(nhentaiCache)}
	for _, bookmark := range nhentaiBookmarks {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(bookmark.Title)), "nhentai gallery ") {
			nhentai.PlaceholderTitles++
		}
	}
	for _, chapter := range nhentaiCache {
		if chapter.Chapter.Title != "Oneshot" {
			nhentai.NonOneshotCachedChapters++
		}
	}
	report := inspectionReport{Summary: summary, Queue: queue, QueueFailures: queueFailures, NHentai: nhentai}
	if found {
		report.ActiveDownload = &active
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		log.Fatal(err)
	}
}

func summarizeQueueFailures(groups []model.ChapterQueueFailureGroup) []queueFailureSummary {
	type key struct{ connector, category string }
	totals := make(map[key]int)
	for _, group := range groups {
		category := domain.ConnectorErrorCategory(errors.New(group.Error))
		totals[key{connector: group.Connector, category: category}] += group.Count
	}
	summaries := make([]queueFailureSummary, 0, len(totals))
	for group, count := range totals {
		summaries = append(summaries, queueFailureSummary{Connector: group.connector, Category: group.category, Count: count})
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Count != summaries[j].Count {
			return summaries[i].Count > summaries[j].Count
		}
		if summaries[i].Connector != summaries[j].Connector {
			return summaries[i].Connector < summaries[j].Connector
		}
		return summaries[i].Category < summaries[j].Category
	})
	return summaries
}
