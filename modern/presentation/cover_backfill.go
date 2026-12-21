package presentation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/model"
)

type coverImageFetcher interface {
	FetchMangaCoverImage(context.Context, model.Bookmark, string) ([]byte, error)
}

type coverBackfillProgress struct {
	State         string    `json:"state"`
	Total         int       `json:"total"`
	Processed     int       `json:"processed"`
	Cached        int       `json:"cached"`
	AlreadyCached int       `json:"alreadyCached"`
	Skipped       int       `json:"skipped"`
	Failed        int       `json:"failed"`
	StartedAt     time.Time `json:"startedAt,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
}

func (s *Server) getCoverBackfillStatus(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"backfill": s.coverBackfillSnapshot()})
}

func (s *Server) startCoverBackfill(c *fiber.Ctx) error {
	if s.store == nil || s.scanner == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "cover backfill is unavailable")
	}
	s.coverBackfillMu.Lock()
	if s.coverBackfill.State == "running" {
		state := s.coverBackfill
		s.coverBackfillMu.Unlock()
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"started": false, "backfill": state})
	}
	now := time.Now().UTC()
	s.coverBackfill = coverBackfillProgress{State: "running", StartedAt: now, UpdatedAt: now}
	state := s.coverBackfill
	s.coverBackfillMu.Unlock()
	go s.runDownloadedCoverBackfill()
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"started": true, "backfill": state})
}

func (s *Server) coverBackfillSnapshot() coverBackfillProgress {
	s.coverBackfillMu.Lock()
	defer s.coverBackfillMu.Unlock()
	return s.coverBackfill
}

func (s *Server) updateCoverBackfill(update func(*coverBackfillProgress)) {
	s.coverBackfillMu.Lock()
	defer s.coverBackfillMu.Unlock()
	update(&s.coverBackfill)
	s.coverBackfill.UpdatedAt = time.Now().UTC()
}

func (s *Server) runDownloadedCoverBackfill() {
	ctx := context.Background()
	bookmarks, total, err := s.store.ListBookmarks(ctx, "", "", 500, 0)
	if err != nil {
		s.finishCoverBackfill(err)
		return
	}
	for offset := len(bookmarks); offset < total; offset += 500 {
		batch, _, err := s.store.ListBookmarks(ctx, "", "", 500, offset)
		if err != nil {
			s.finishCoverBackfill(err)
			return
		}
		bookmarks = append(bookmarks, batch...)
	}
	sources, err := s.store.ListCanonicalTitleSources(ctx)
	if err != nil {
		s.finishCoverBackfill(err)
		return
	}
	canonical := groupCanonicalBookmarks(bookmarks, sources, map[string][]model.CachedChapter{}, map[string]map[string]struct{}{}, true)
	sourceBookmarks := make(map[string]model.Bookmark, len(bookmarks))
	for _, bookmark := range bookmarks {
		sourceBookmarks[downloadUsageKey(bookmark.Connector, bookmark.MangaID)] = bookmark
	}
	s.updateCoverBackfill(func(state *coverBackfillProgress) { state.Total = len(canonical) })
	if len(canonical) == 0 {
		s.updateCoverBackfill(func(state *coverBackfillProgress) { state.State = "complete" })
		return
	}

	workers := min(4, len(canonical))
	jobs := make(chan model.Bookmark)
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for bookmark := range jobs {
				outcome, err := s.backfillOneCover(ctx, bookmark, sourceBookmarks, s.scanner)
				s.updateCoverBackfill(func(state *coverBackfillProgress) {
					state.Processed++
					switch outcome {
					case "cached":
						state.Cached++
					case "already-cached":
						state.AlreadyCached++
					case "skipped":
						state.Skipped++
					case "failed":
						state.Failed++
						if state.LastError == "" && err != nil {
							state.LastError = err.Error()
						}
					}
				})
			}
		}()
	}
	for _, bookmark := range canonical {
		jobs <- bookmark
	}
	close(jobs)
	wait.Wait()
	s.updateCoverBackfill(func(state *coverBackfillProgress) {
		if state.Failed == 0 {
			state.State = "complete"
		} else {
			state.State = "complete_with_errors"
		}
	})
}

func (s *Server) backfillOneCover(ctx context.Context, primary model.Bookmark, sourceBookmarks map[string]model.Bookmark, fetcher coverImageFetcher) (string, error) {
	cachePath, _ := s.mangaCoverCachePath(primary.Connector, primary.MangaID, "")
	if info, err := os.Stat(cachePath); err == nil && coverCacheFresh(info, time.Now()) {
		return "already-cached", nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "failed", fmt.Errorf("inspect %s cover cache: %w", primary.Title, err)
	}

	sources := primary.Sources
	if len(sources) == 0 {
		sources = []model.CanonicalTitleSource{{Connector: primary.Connector, MangaID: primary.MangaID, IsPrimary: true}}
	}
	sort.SliceStable(sources, func(i, j int) bool { return sources[i].IsPrimary && !sources[j].IsPrimary })
	var lastErr error
	attempted := 0
	seen := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		key := downloadUsageKey(source.Connector, source.MangaID)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		bookmark, found := sourceBookmarks[key]
		if !found {
			continue
		}
		attempted++
		data, err := s.fetchCoverWithLimits(ctx, bookmark, fetcher)
		if err != nil {
			lastErr = err
			continue
		}
		encoded, err := encodeCoverJPEG(data)
		if err != nil {
			lastErr = err
			continue
		}
		if err := writeCachedCover(cachePath, encoded); err != nil {
			lastErr = err
			continue
		}
		return "cached", nil
	}
	if lastErr != nil {
		return "failed", fmt.Errorf("cache cover for %s from linked sources: %w", primary.Title, lastErr)
	}
	if attempted == 0 {
		return "skipped", nil
	}
	return "failed", fmt.Errorf("no linked source returned a cover for %s", primary.Title)
}

func (s *Server) fetchCoverWithLimits(ctx context.Context, bookmark model.Bookmark, fetcher coverImageFetcher) ([]byte, error) {
	connector := strings.ToLower(strings.TrimSpace(bookmark.Connector))
	if connector == "" {
		return nil, errors.New("cover source connector is empty")
	}
	sourceSemaphore := s.coverSourceSemaphore(connector)
	select {
	case sourceSemaphore <- struct{}{}:
		defer func() { <-sourceSemaphore }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	s.coverMu.Lock()
	if s.coverSem == nil {
		s.coverSem = make(chan struct{}, 4)
	}
	semaphore := s.coverSem
	s.coverMu.Unlock()
	select {
	case semaphore <- struct{}{}:
		defer func() { <-semaphore }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	requestContext, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return fetcher.FetchMangaCoverImage(requestContext, bookmark, "")
}

func (s *Server) coverSourceSemaphore(connector string) chan struct{} {
	s.coverMu.Lock()
	defer s.coverMu.Unlock()
	if s.coverSourceSem == nil {
		s.coverSourceSem = make(map[string]chan struct{})
	}
	if s.coverSourceSem[connector] == nil {
		s.coverSourceSem[connector] = make(chan struct{}, 1)
	}
	return s.coverSourceSem[connector]
}

func (s *Server) finishCoverBackfill(err error) {
	s.updateCoverBackfill(func(state *coverBackfillProgress) {
		state.State = "failed"
		state.Failed++
		state.LastError = err.Error()
	})
}
