package presentation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/model"
)

const maxMALRatingDatasetBytes = 128 << 20

type fetchedMALRatingDataset struct {
	name         string
	data         []byte
	etag         string
	lastModified string
	fresh        bool
	issue        error
}

type ratingTitleGroup struct {
	key     string
	title   string
	targets []model.MangaRatingTarget
}

func (s *Server) getMangaRatingRefreshStatus(c *fiber.Ctx) error {
	state, err := s.store.MangaRatingRefreshStatus(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"refresh": state})
}

func (s *Server) startMangaRatingRefresh(c *fiber.Ctx) error {
	s.ratingMu.Lock()
	if s.ratingActive {
		s.ratingMu.Unlock()
		state, err := s.store.MangaRatingRefreshStatus(c.Context())
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"started": false, "refresh": state})
	}
	targets, err := s.store.ListMangaRatingTargets(c.Context())
	if err != nil {
		s.ratingMu.Unlock()
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	groups := groupMangaRatingTargets(targets)
	initial := model.MangaRatingRefreshState{
		State: "running", StartedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		Total: len(groups),
	}
	if err := s.store.SetMangaRatingRefreshState(c.Context(), initial); err != nil {
		s.ratingMu.Unlock()
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	s.ratingActive = true
	ctx, cancel := context.WithCancel(context.Background())
	s.ratingMu.Unlock()
	go func() {
		defer func() {
			cancel()
			s.ratingMu.Lock()
			s.ratingActive = false
			s.ratingMu.Unlock()
		}()
		s.refreshMALRatings(ctx, targets, initial)
	}()
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"started": true, "refresh": initial})
}

func groupMangaRatingTargets(targets []model.MangaRatingTarget) []ratingTitleGroup {
	byKey := make(map[string]*ratingTitleGroup, len(targets))
	for _, target := range targets {
		key := model.NormalizeRatingTitle(target.Title)
		if key == "" {
			key = "\x00" + target.Connector + "\x00" + target.MangaID
		}
		group := byKey[key]
		if group == nil {
			group = &ratingTitleGroup{key: key, title: target.Title}
			byKey[key] = group
		}
		group.targets = append(group.targets, target)
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	groups := make([]ratingTitleGroup, 0, len(keys))
	for _, key := range keys {
		groups = append(groups, *byKey[key])
	}
	return groups
}

func (s *Server) refreshMALRatings(ctx context.Context, targets []model.MangaRatingTarget, state model.MangaRatingRefreshState) {
	checksums, err := s.store.MangaRatingDatasetHashes(ctx)
	if err != nil {
		state.State = "failed"
		state.Failed++
		state.LastError = appendRatingError(state.LastError, err.Error())
		state.UpdatedAt = time.Now().UTC()
		_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
		return
	}
	groups := pendingRatingGroups(groupMangaRatingTargets(targets), checksums[model.MALCatalogDataset], checksums[model.MALRankingDataset])
	state.Total = len(groups)
	state.Matched = 0
	state.Unmatched = 0
	state.Failed = 0
	state.LastError = ""
	state.UpdatedAt = time.Now().UTC()
	if len(groups) == 0 {
		state.State = "complete"
		state.LastError = ""
		_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
		return
	}
	_ = s.store.SetMangaRatingRefreshState(context.Background(), state)

	lookupGroups := make([]ratingTitleGroup, 0, len(groups))
	carriedRatings := make([]model.MangaRating, 0)
	for _, group := range groups {
		if existing, conflict := consistentMALRatedTarget(group.targets); existing != nil {
			state.Matched++
			for _, target := range group.targets {
				if target.Rating != nil && target.MALID == existing.MALID {
					continue
				}
				carriedRatings = append(carriedRatings, ratingFromTarget(*existing, target, time.Now().UTC()))
			}
		} else if conflict {
			state.Unmatched++
			state.LastError = appendRatingError(state.LastError, "duplicate bookmark title has conflicting cached MAL IDs")
		} else {
			lookupGroups = append(lookupGroups, group)
		}
	}
	groups = lookupGroups
	if len(groups) == 0 {
		if err := s.store.UpsertMangaRatings(ctx, carriedRatings); err != nil {
			state.State = "failed"
			state.Failed++
			state.LastError = appendRatingError(state.LastError, err.Error())
		} else {
			state.State = "complete"
		}
		state.UpdatedAt = time.Now().UTC()
		_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
		return
	}

	catalog, haveCatalog := s.readCachedMALRatingDataset(ctx, model.MALCatalogDataset)
	rankings, haveRankings := s.readCachedMALRatingDataset(ctx, model.MALRankingDataset)
	client := s.ratingHTTP
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	catalogURL := s.ratingCatalogURL
	if catalogURL == "" {
		catalogURL = model.MALMangaCatalogURL
	}
	rankingURL := s.ratingRankingURL
	if rankingURL == "" {
		rankingURL = model.MALMangaRankingURL
	}
	if !haveCatalog {
		catalog = s.fetchMALRatingDataset(ctx, client, model.MALCatalogDataset, catalogURL)
	}
	if !haveRankings {
		rankings = s.fetchMALRatingDataset(ctx, client, model.MALRankingDataset, rankingURL)
	}
	for _, dataset := range []fetchedMALRatingDataset{catalog, rankings} {
		if dataset.issue != nil {
			state.Failed++
			state.LastError = appendRatingError(state.LastError, dataset.name+": "+dataset.issue.Error())
		}
	}
	if len(catalog.data) == 0 || len(rankings.data) == 0 {
		state.State = "failed"
		if state.LastError == "" {
			state.LastError = "MAL datasets are unavailable and no cached copy exists."
		}
		state.UpdatedAt = time.Now().UTC()
		_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
		return
	}
	resolver, err := model.ParseMALRatingDatasets(bytes.NewReader(catalog.data), bytes.NewReader(rankings.data))
	if err != nil {
		state.State = "failed"
		state.Failed++
		state.LastError = appendRatingError(state.LastError, err.Error())
		state.UpdatedAt = time.Now().UTC()
		_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
		return
	}
	now := time.Now().UTC()
	if catalog.fresh {
		if err := s.store.SaveMangaRatingDataset(ctx, catalog.name, catalog.etag, catalog.lastModified, catalog.data, now); err != nil {
			state.Failed++
			state.LastError = appendRatingError(state.LastError, err.Error())
		}
	}
	if rankings.fresh {
		if err := s.store.SaveMangaRatingDataset(ctx, rankings.name, rankings.etag, rankings.lastModified, rankings.data, now); err != nil {
			state.Failed++
			state.LastError = appendRatingError(state.LastError, err.Error())
		}
	}
	catalogHash := ratingDataHash(catalog.data)
	rankingHash := ratingDataHash(rankings.data)

	allRatings := carriedRatings
	for index, group := range groups {
		if ctx.Err() != nil {
			state.State = "failed"
			state.Failed++
			state.LastError = appendRatingError(state.LastError, "rating refresh was interrupted")
			state.UpdatedAt = time.Now().UTC()
			_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
			return
		}
		if allTargetsAlreadyChecked(group.targets, catalogHash, rankingHash) {
			state.Unmatched++
			continue
		}
		resolved := resolver.Resolve(group.title)
		resolved.CatalogSHA256 = catalogHash
		resolved.RankingSHA256 = rankingHash
		resolved.UpdatedAt = now
		if resolved.MALID != "" {
			state.Matched++
		} else {
			state.Unmatched++
		}
		if resolved.Rating == nil {
			if existing := firstRatedTarget(group.targets); existing != nil && existing.Rating != nil {
				// Keep a verified partial rating when MAL has no valid score. If MAL
				// identifies the title, retain that ID while keeping the rating's
				// original source URL for provenance.
				resolved.Rating = existing.Rating
				resolved.RatingCount = existing.RatingCount
				resolved.SourceURL = existing.SourceURL
				if resolved.MALID == "" {
					resolved.MatchedTitle = existing.MatchedTitle
					resolved.MALID = existing.MALID
					resolved.MatchStatus = existing.MatchStatus + "; no exact MAL title/alias match"
				} else {
					resolved.MatchStatus += "; retained verified rating because MAL score is unavailable"
				}
			}
		}
		for _, target := range group.targets {
			allRatings = append(allRatings, ratingForTarget(resolved, target))
		}
		if (index+1)%50 == 0 {
			state.UpdatedAt = time.Now().UTC()
			_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
		}
	}
	if err := s.store.UpsertMangaRatings(ctx, allRatings); err != nil {
		state.State = "failed"
		state.Failed++
		state.LastError = appendRatingError(state.LastError, err.Error())
		state.UpdatedAt = time.Now().UTC()
		_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
		return
	}
	if state.Failed > 0 {
		state.State = "complete_with_errors"
	} else {
		state.State = "complete"
	}
	state.UpdatedAt = time.Now().UTC()
	_ = s.store.SetMangaRatingRefreshState(context.Background(), state)
}

func pendingRatingGroups(groups []ratingTitleGroup, catalogHash, rankingHash string) []ratingTitleGroup {
	pending := make([]ratingTitleGroup, 0, len(groups))
	for _, group := range groups {
		complete := len(group.targets) > 0
		for _, target := range group.targets {
			if target.Rating != nil && target.MALID != "" {
				continue
			}
			if catalogHash != "" && rankingHash != "" && target.MatchStatus != "" && target.CatalogSHA256 == catalogHash && target.RankingSHA256 == rankingHash {
				continue
			}
			complete = false
			break
		}
		if !complete {
			pending = append(pending, group)
		}
	}
	return pending
}

func (s *Server) readCachedMALRatingDataset(ctx context.Context, name string) (fetchedMALRatingDataset, bool) {
	cached, found, err := s.store.MangaRatingDataset(ctx, name)
	if err != nil || !found {
		return fetchedMALRatingDataset{name: name, issue: err}, false
	}
	return fetchedMALRatingDataset{
		name: name, data: cached.CSV, etag: cached.ETag, lastModified: cached.LastModified,
	}, true
}

func consistentMALRatedTarget(targets []model.MangaRatingTarget) (*model.MangaRatingTarget, bool) {
	var selected *model.MangaRatingTarget
	for index := range targets {
		if targets[index].Rating == nil || targets[index].MALID == "" {
			continue
		}
		if selected == nil {
			selected = &targets[index]
		} else if selected.MALID != targets[index].MALID || selected.Rating == nil || *selected.Rating != *targets[index].Rating {
			return nil, true
		}
	}
	return selected, false
}

func ratingFromTarget(source, target model.MangaRatingTarget, updatedAt time.Time) model.MangaRating {
	return model.MangaRating{
		Connector: target.Connector, MangaID: target.MangaID, Rating: source.Rating, RatingCount: source.RatingCount,
		MatchedTitle: source.MatchedTitle, MALID: source.MALID, SourceURL: source.SourceURL, MatchStatus: source.MatchStatus,
		CatalogSHA256: source.CatalogSHA256, RankingSHA256: source.RankingSHA256, UpdatedAt: updatedAt,
	}
}

func ratingForTarget(resolved model.MangaRating, target model.MangaRatingTarget) model.MangaRating {
	resolved.Connector = target.Connector
	resolved.MangaID = target.MangaID
	return resolved
}

func allTargetsAlreadyChecked(targets []model.MangaRatingTarget, catalogHash, rankingHash string) bool {
	if len(targets) == 0 {
		return false
	}
	for _, target := range targets {
		if target.MatchStatus == "" || target.CatalogSHA256 != catalogHash || target.RankingSHA256 != rankingHash {
			return false
		}
	}
	return true
}

func firstRatedTarget(targets []model.MangaRatingTarget) *model.MangaRatingTarget {
	for index := range targets {
		if targets[index].Rating != nil {
			return &targets[index]
		}
	}
	return nil
}

func (s *Server) fetchMALRatingDataset(ctx context.Context, client *http.Client, name, sourceURL string) fetchedMALRatingDataset {
	result := fetchedMALRatingDataset{name: name}
	cached, hasCache, cacheErr := s.store.MangaRatingDataset(ctx, name)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		result.issue = err
		return result
	}
	request.Header.Set("User-Agent", "HakuNeko-Go/1.0 (MAL community rating data cache)")
	if hasCache {
		if cached.ETag != "" {
			request.Header.Set("If-None-Match", cached.ETag)
		}
		if cached.LastModified != "" {
			request.Header.Set("If-Modified-Since", cached.LastModified)
		}
	}
	response, err := client.Do(request)
	if err != nil {
		if hasCache {
			result.data = cached.CSV
			result.etag = cached.ETag
			result.lastModified = cached.LastModified
			result.issue = fmt.Errorf("request failed; using cached dataset: %w", err)
			return result
		}
		if cacheErr != nil {
			result.issue = fmt.Errorf("request failed (%v), and cached dataset is unusable: %w", err, cacheErr)
		} else {
			result.issue = err
		}
		return result
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotModified {
		if !hasCache {
			result.issue = errors.New("server returned not-modified but no local dataset is cached")
			return result
		}
		result.data = cached.CSV
		result.etag = cached.ETag
		result.lastModified = cached.LastModified
		return result
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		requestErr := fmt.Errorf("request returned HTTP %d", response.StatusCode)
		if hasCache {
			result.data = cached.CSV
			result.etag = cached.ETag
			result.lastModified = cached.LastModified
			result.issue = fmt.Errorf("%w; using cached dataset", requestErr)
			return result
		}
		if cacheErr != nil {
			result.issue = fmt.Errorf("%w; cached dataset is unusable: %v", requestErr, cacheErr)
		} else {
			result.issue = requestErr
		}
		return result
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxMALRatingDatasetBytes+1))
	if err != nil {
		result.issue = fmt.Errorf("read response: %w", err)
		return result
	}
	if len(data) == 0 || len(data) > maxMALRatingDatasetBytes {
		result.issue = fmt.Errorf("dataset response has invalid size %d bytes", len(data))
		return result
	}
	result.data = data
	result.etag = response.Header.Get("ETag")
	result.lastModified = response.Header.Get("Last-Modified")
	result.fresh = true
	return result
}

func ratingDataHash(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func appendRatingError(existing, next string) string {
	if strings.TrimSpace(next) == "" {
		return existing
	}
	if existing == "" {
		return next
	}
	return existing + "; " + next
}
