package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

type result struct {
	Connector          string   `json:"connector"`
	Bookmarks          int      `json:"bookmarks"`
	ChapterLists       int      `json:"chapterLists"`
	ChapterErrors      int      `json:"chapterErrors"`
	ImageLists         int      `json:"imageLists"`
	ImageErrors        int      `json:"imageErrors"`
	EnglishChapters    int      `json:"englishChapters"`
	IndonesianChapters int      `json:"indonesianChapters"`
	Errors             []string `json:"errors,omitempty"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := conf.Load()
	if err != nil {
		return err
	}
	store, err := model.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer store.Close()
	connectors := domain.NewConnectors()
	sourceFilter := strings.ToLower(strings.TrimSpace(os.Getenv("HAKUNEKO_SOURCE")))
	ids := []string{"batoto", "hentai2read", "mangakakalotfun", "mangant", "tsumino"}
	if sourceFilter == "all" {
		ids = make([]string, 0, len(connectors))
		for id := range connectors {
			ids = append(ids, id)
		}
		sort.Strings(ids)
	} else if sourceFilter != "" {
		ids = []string{sourceFilter}
	}
	bookmarkLimit := 0
	if rawLimit := strings.TrimSpace(os.Getenv("HAKUNEKO_BOOKMARK_LIMIT")); rawLimit != "" {
		parsedLimit, parseErr := strconv.Atoi(rawLimit)
		if parseErr != nil || parsedLimit < 1 {
			return errors.New("HAKUNEKO_BOOKMARK_LIMIT must be a positive integer")
		}
		bookmarkLimit = parsedLimit
	}
	pageSize := 500
	if bookmarkLimit > 0 && bookmarkLimit < pageSize {
		pageSize = bookmarkLimit
	}
	requestTimeout, err := connectorCheckTimeout(bookmarkLimit, os.Getenv("HAKUNEKO_REQUEST_TIMEOUT_SECONDS"))
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: requestTimeout}
	ctx := context.Background()
	results := make([]result, 0, len(ids))
	var failures int
	for _, id := range ids {
		connector := connectors[id]
		if connector == nil {
			return fmt.Errorf("connector %q is not registered", id)
		}
		current := result{Connector: id}
		for offset := 0; ; offset += pageSize {
			bookmarks, total, err := store.ListBookmarks(ctx, "", id, pageSize, offset)
			if err != nil {
				return err
			}
			for _, bookmark := range bookmarks {
				current.Bookmarks++
				requestCtx, cancel := context.WithTimeout(ctx, requestTimeout)
				chapters, err := connector.ListChapters(requestCtx, client, bookmark)
				if err != nil {
					current.ChapterErrors++
					current.Errors = append(current.Errors, fmt.Sprintf("%s (%s): chapter list: %s", bookmark.Title, bookmark.MangaID, err))
					cancel()
					continue
				}
				current.ChapterLists++
				var sample *domain.Chapter
				for index := range chapters {
					switch strings.ToLower(strings.TrimSpace(chapters[index].Language)) {
					case "en", "english":
						current.EnglishChapters++
						if sample == nil {
							sample = &chapters[index]
						}
					case "id", "indonesian", "bahasa indonesia":
						current.IndonesianChapters++
						if sample == nil {
							sample = &chapters[index]
						}
					}
				}
				if sample != nil {
					pages, pageErr := connector.ListPages(requestCtx, client, *sample)
					if pageErr != nil {
						current.ImageErrors++
						current.Errors = append(current.Errors, fmt.Sprintf("%s (%s): image list for %s: %s", bookmark.Title, bookmark.MangaID, sample.Title, pageErr))
					} else if len(pages) > 0 {
						current.ImageLists++
					} else {
						current.ImageErrors++
						current.Errors = append(current.Errors, fmt.Sprintf("%s (%s): image list for %s: connector returned no pages", bookmark.Title, bookmark.MangaID, sample.Title))
					}
				}
				cancel()
			}
			if bookmarkLimit > 0 && current.Bookmarks >= bookmarkLimit {
				break
			}
			if offset+len(bookmarks) >= total || len(bookmarks) == 0 {
				break
			}
		}
		failures += current.ChapterErrors + current.ImageErrors
		results = append(results, current)
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		return err
	}
	if failures > 0 {
		return fmt.Errorf("%d source checks failed; see per-source errors above", failures)
	}
	if len(results) == 0 {
		return errors.New("no source checks were run")
	}
	return nil
}

func connectorCheckTimeout(bookmarkLimit int, configured string) (time.Duration, error) {
	requestTimeout := 45 * time.Second
	if bookmarkLimit > 0 {
		requestTimeout = 12 * time.Second
	}
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return requestTimeout, nil
	}
	seconds, err := strconv.Atoi(configured)
	if err != nil || seconds < 1 || seconds > 300 {
		return 0, errors.New("HAKUNEKO_REQUEST_TIMEOUT_SECONDS must be an integer from 1 to 300")
	}
	return time.Duration(seconds) * time.Second, nil
}
