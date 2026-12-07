package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	filePath := flag.String("file", "", "text file containing one supported manga URL per line")
	planPath := flag.String("plan", "", "write a read-only domain-sorted link classification plan under /tmp")
	queueConnector := flag.String("queue-connector", "", "queue all supported chapters for URLs from this connector")
	flag.Parse()
	if strings.TrimSpace(*filePath) == "" {
		return errors.New("-file is required")
	}

	contents, err := os.ReadFile(*filePath)
	if err != nil {
		return fmt.Errorf("read bookmark URL file: %w", err)
	}
	if strings.TrimSpace(*planPath) != "" {
		plan, err := planBookmarkLinks(*filePath, contents)
		if err != nil {
			return fmt.Errorf("plan bookmark links: %w", err)
		}
		if err := writeBookmarkLinkPlan(*planPath, plan); err != nil {
			return err
		}
		fmt.Printf("plan: path=%s links=%d supportedTitles=%d chapterLinks=%d unsupportedManga=%d other=%d hosts=%d\n",
			*planPath, plan.Stats.UniqueURLs, plan.Stats.SupportedTitles, plan.Stats.ChapterLinks,
			plan.Stats.UnsupportedManga, plan.Stats.OtherLinks, len(plan.ByHost))
		return nil
	}
	fields := strings.Fields(string(contents))
	if len(fields) == 0 {
		return errors.New("bookmark URL file contains no URLs")
	}

	bookmarks := make([]model.Bookmark, 0, len(fields))
	invalid := make([]string, 0)
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		bookmark, err := domain.BookmarkFromURL(field)
		if err != nil {
			invalid = append(invalid, fmt.Sprintf("%s: %v", field, err))
			continue
		}
		key := bookmark.Connector + "\n" + bookmark.MangaID
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		bookmarks = append(bookmarks, bookmark)
	}
	if len(bookmarks) == 0 {
		return errors.New("bookmark URL file contains no supported URLs")
	}
	recognized := len(bookmarks)

	connectorToQueue := strings.ToLower(strings.TrimSpace(*queueConnector))
	if connectorToQueue != "" {
		if _, ok := domain.NewConnectors()[connectorToQueue]; !ok {
			return fmt.Errorf("unknown queue connector %q", connectorToQueue)
		}
	}

	cfg, err := conf.Load()
	if err != nil {
		return fmt.Errorf("load HakuNeko config: %w", err)
	}
	store, err := model.Open(cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("open HakuNeko library: %w", err)
	}
	defer store.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	bookmarks, blocked, err := excludeDeletedBookmarks(ctx, store, bookmarks)
	if err != nil {
		return fmt.Errorf("check deleted-title records: %w", err)
	}
	for _, item := range blocked {
		fmt.Fprintf(os.Stderr, "blocked deleted title: %s [%s]: %s\n", item.Bookmark.Title, item.Bookmark.Connector, item.Warning)
	}
	added, err := store.AddBookmarks(ctx, bookmarks)
	if err != nil {
		return fmt.Errorf("save bookmarks: %w", err)
	}
	fmt.Printf("bookmarks: requested=%d recognized=%d added=%d skipped=%d blockedDeleted=%d\n", len(fields), recognized, added, len(bookmarks)-added, len(blocked))

	if connectorToQueue != "" {
		scanner := domain.NewScanner(store, cfg.DownloadDir, cfg.UseSubdirectory, cfg.ChapterFormat)
		queuedTitles := 0
		queuedChapters := 0
		var queueErrors []string
		for _, candidate := range bookmarks {
			if candidate.Connector != connectorToQueue {
				continue
			}
			bookmark, err := store.GetBookmark(ctx, candidate.Connector, candidate.MangaID)
			if err != nil {
				queueErrors = append(queueErrors, fmt.Sprintf("%s: load bookmark: %v", candidate.Title, err))
				continue
			}
			queued, total, err := scanner.QueueAllMangaChapters(ctx, bookmark)
			if err != nil {
				queueErrors = append(queueErrors, fmt.Sprintf("%s: %v", bookmark.Title, err))
				continue
			}
			queuedTitles++
			queuedChapters += queued
			fmt.Printf("%s: queued=%d sourceChapters=%d\n", bookmark.Title, queued, total)
		}
		fmt.Printf("queue: connector=%s titles=%d queuedChapters=%d\n", connectorToQueue, queuedTitles, queuedChapters)
		if len(queueErrors) > 0 {
			return fmt.Errorf("queue completed with errors: %s", strings.Join(queueErrors, "; "))
		}
	}
	for _, message := range invalid {
		fmt.Fprintf(os.Stderr, "invalid: %s\n", message)
	}
	if len(invalid) > 0 {
		return fmt.Errorf("saved supported bookmarks, but rejected %d URL(s)", len(invalid))
	}
	return nil
}

type blockedDeletedBookmark struct {
	Bookmark model.Bookmark
	Warning  string
}

func excludeDeletedBookmarks(ctx context.Context, store *model.Store, bookmarks []model.Bookmark) ([]model.Bookmark, []blockedDeletedBookmark, error) {
	active := make([]model.Bookmark, 0, len(bookmarks))
	blocked := make([]blockedDeletedBookmark, 0)
	for _, bookmark := range bookmarks {
		deleted, found, err := store.GetDeletedTitle(ctx, bookmark.Connector, bookmark.MangaID)
		if err != nil {
			return nil, nil, err
		}
		if found {
			blocked = append(blocked, blockedDeletedBookmark{Bookmark: bookmark, Warning: deleted.WarningAt(time.Now().UTC())})
			continue
		}
		active = append(active, bookmark)
	}
	return active, blocked, nil
}
