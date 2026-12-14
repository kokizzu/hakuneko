package model

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	MALMangaCatalogURL  = "https://raw.githubusercontent.com/AnimaFlow/maldig/master/data/manga.csv"
	MALMangaRankingURL  = "https://raw.githubusercontent.com/AnimaFlow/maldig/master/data/manga-ranking.csv"
	MALCatalogDataset   = "maldig-manga"
	MALRankingDataset   = "maldig-manga-ranking"
	maxRatingDatasetLen = 128 << 20
)

type MangaRating struct {
	Connector     string
	MangaID       string
	Rating        *float64
	RatingCount   *int64
	MatchedTitle  string
	MALID         string
	SourceURL     string
	MatchStatus   string
	CatalogSHA256 string
	RankingSHA256 string
	UpdatedAt     time.Time
}

type MangaRatingTarget struct {
	Connector     string
	MangaID       string
	Title         string
	Rating        *float64
	RatingCount   *int64
	MatchedTitle  string
	MALID         string
	SourceURL     string
	MatchStatus   string
	CatalogSHA256 string
	RankingSHA256 string
}

type MangaRatingDatasetCache struct {
	Dataset      string
	ETag         string
	LastModified string
	SHA256       string
	CSV          []byte
	FetchedAt    time.Time
}

type MangaRatingRefreshState struct {
	State     string    `json:"state"`
	StartedAt time.Time `json:"startedAt,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
	Total     int       `json:"total"`
	Matched   int       `json:"matched"`
	Unmatched int       `json:"unmatched"`
	Failed    int       `json:"failed"`
	LastError string    `json:"lastError,omitempty"`
}

type MangaRatingImportSummary struct {
	Rows         int `json:"rows"`
	VerifiedRows int `json:"verifiedRows"`
	Imported     int `json:"imported"`
	Unmatched    int `json:"unmatched"`
	Skipped      int `json:"skipped"`
	Invalid      int `json:"invalid"`
	Conflicts    int `json:"conflicts"`
}

type MALRatingResolver struct {
	records  map[string]malCatalogRecord
	aliases  map[string]map[string]struct{}
	rankings map[string]*malRankingRecord
}

type malCatalogRecord struct {
	id        string
	title     string
	nsfw      string
	genres    string
	mediaType string
}

type malRankingRecord struct {
	mean            string
	numScoringUsers string
	fullRecord      []string
	conflicting     bool
}

type malCatalogHeaders struct {
	id, title, alternateTitles, nsfw, genres, mediaType int
}

type malRankingHeaders struct {
	id, mean, numScoringUsers int
}

func NormalizeRatingTitle(value string) string {
	value = cases.Fold().String(norm.NFKD.String(value))
	var normalized strings.Builder
	normalized.Grow(len(value))
	for _, character := range value {
		if character >= '0' && character <= '9' || character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || isUnicodeAlphaNumeric(character) {
			normalized.WriteRune(character)
		}
	}
	return normalized.String()
}

func isUnicodeAlphaNumeric(character rune) bool {
	return unicode.IsLetter(character) || unicode.IsNumber(character)
}

func ParseMALRatingDatasets(catalogCSV, rankingCSV io.Reader) (*MALRatingResolver, error) {
	if catalogCSV == nil || rankingCSV == nil {
		return nil, errors.New("both MAL catalog and ranking datasets are required")
	}
	resolver := &MALRatingResolver{
		records:  make(map[string]malCatalogRecord),
		aliases:  make(map[string]map[string]struct{}),
		rankings: make(map[string]*malRankingRecord),
	}
	if err := resolver.readCatalog(catalogCSV); err != nil {
		return nil, fmt.Errorf("read MAL catalog: %w", err)
	}
	if err := resolver.readRankings(rankingCSV); err != nil {
		return nil, fmt.Errorf("read MAL rankings: %w", err)
	}
	if len(resolver.records) == 0 || len(resolver.rankings) == 0 {
		return nil, errors.New("MAL datasets contain no usable catalog or ranking records")
	}
	return resolver, nil
}

func (resolver *MALRatingResolver) readCatalog(source io.Reader) error {
	reader := csv.NewReader(source)
	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\ufeff")
	}
	indices, err := requireMALCatalogHeaders(header)
	if err != nil {
		return err
	}
	for line := 2; ; line++ {
		row, readErr := reader.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return fmt.Errorf("line %d: %w", line, readErr)
		}
		id := fieldAt(row, indices.id)
		if id == "" {
			continue
		}
		item := malCatalogRecord{
			id:        id,
			title:     fieldAt(row, indices.title),
			nsfw:      fieldAt(row, indices.nsfw),
			genres:    fieldAt(row, indices.genres),
			mediaType: fieldAt(row, indices.mediaType),
		}
		resolver.records[id] = item
		aliases := []string{item.title}
		aliases = append(aliases, malAlternativeTitles(fieldAt(row, indices.alternateTitles))...)
		for _, alias := range aliases {
			key := NormalizeRatingTitle(alias)
			if key == "" {
				continue
			}
			if resolver.aliases[key] == nil {
				resolver.aliases[key] = make(map[string]struct{})
			}
			resolver.aliases[key][id] = struct{}{}
		}
	}
	return nil
}

func (resolver *MALRatingResolver) readRankings(source io.Reader) error {
	reader := csv.NewReader(source)
	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\ufeff")
	}
	indices, err := requireMALRankingHeaders(header)
	if err != nil {
		return err
	}
	for line := 2; ; line++ {
		row, readErr := reader.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return fmt.Errorf("line %d: %w", line, readErr)
		}
		id := fieldAt(row, indices.id)
		if id == "" {
			continue
		}
		item := &malRankingRecord{
			mean:            fieldAt(row, indices.mean),
			numScoringUsers: fieldAt(row, indices.numScoringUsers),
			fullRecord:      append([]string(nil), row...),
		}
		if previous, found := resolver.rankings[id]; found {
			if !equalStringSlices(previous.fullRecord, item.fullRecord) {
				previous.conflicting = true
				resolver.rankings[id] = previous
			}
			continue
		}
		resolver.rankings[id] = item
	}
	return nil
}

func (resolver *MALRatingResolver) Resolve(title string) MangaRating {
	result := MangaRating{MatchStatus: "No exact title/alias match"}
	if archiveRatingTitle.MatchString(title) {
		result.MatchStatus = "Archive edition; not assessed"
		return result
	}
	ids := resolver.aliases[NormalizeRatingTitle(title)]
	if len(ids) == 0 {
		return result
	}
	if len(ids) > 1 {
		result.MatchStatus = fmt.Sprintf("Ambiguous: %d catalog matches; manual review required", len(ids))
		return result
	}
	var id string
	for id = range ids {
	}
	record := resolver.records[id]
	if !malCatalogEligible(record) {
		result.MatchStatus = "Outside general manga catalog scope"
		return result
	}
	result.MALID = id
	result.MatchedTitle = record.title
	result.SourceURL = "https://myanimelist.net/manga/" + url.PathEscape(id)
	ranking, found := resolver.rankings[id]
	if !found || ranking == nil || ranking.conflicting {
		result.MatchStatus = "Matched, score unavailable or conflicting"
		return result
	}
	score, err := strconv.ParseFloat(strings.TrimSpace(ranking.mean), 64)
	if err != nil || math.IsNaN(score) || math.IsInf(score, 0) || score <= 0 || score > 10 {
		result.MatchStatus = "Matched, score unavailable or conflicting"
		return result
	}
	result.Rating = &score
	if count, parseErr := strconv.ParseInt(strings.TrimSpace(ranking.numScoringUsers), 10, 64); parseErr == nil && count >= 0 {
		result.RatingCount = &count
	}
	result.MatchStatus = "Exact title/alias match"
	return result
}

func malCatalogEligible(record malCatalogRecord) bool {
	nsfw := strings.ToLower(strings.Trim(strings.TrimSpace(record.nsfw), `"`))
	if nsfw != "white" && nsfw != "gray" && nsfw != "grey" {
		return false
	}
	mediaType := strings.ToLower(strings.Trim(strings.TrimSpace(record.mediaType), `"`))
	if mediaType == "novel" || mediaType == "light_novel" {
		return false
	}
	var genres []json.RawMessage
	if err := json.Unmarshal([]byte(record.genres), &genres); err != nil || genres == nil {
		return false
	}
	for _, rawGenre := range genres {
		var name string
		if err := json.Unmarshal(rawGenre, &name); err != nil {
			var genre map[string]json.RawMessage
			if err := json.Unmarshal(rawGenre, &genre); err != nil {
				continue
			}
			if encoded, found := genre["name"]; found {
				_ = json.Unmarshal(encoded, &name)
			}
		}
		switch strings.ToLower(name) {
		case "hentai", "erotica", "pornographic":
			return false
		}
	}
	return true
}

func malAlternativeTitles(encoded string) []string {
	var values map[string]json.RawMessage
	if err := json.Unmarshal([]byte(encoded), &values); err != nil {
		return nil
	}
	result := make([]string, 0)
	for _, key := range []string{"en", "ja", "synonyms", "synonymns"} {
		raw, found := values[key]
		if !found {
			continue
		}
		var one string
		if json.Unmarshal(raw, &one) == nil {
			result = append(result, one)
			continue
		}
		var many []json.RawMessage
		if json.Unmarshal(raw, &many) != nil {
			continue
		}
		for _, item := range many {
			if json.Unmarshal(item, &one) == nil {
				result = append(result, one)
			}
		}
	}
	return result
}

func requireMALCatalogHeaders(header []string) (malCatalogHeaders, error) {
	columns := headerIndex(header)
	indices := malCatalogHeaders{}
	for name, target := range map[string]*int{
		"id": &indices.id, "title": &indices.title, "alternative_titles": &indices.alternateTitles,
		"nsfw": &indices.nsfw, "genres": &indices.genres, "media_type": &indices.mediaType,
	} {
		index, found := columns[name]
		if !found {
			return malCatalogHeaders{}, fmt.Errorf("catalog is missing required column %q", name)
		}
		*target = index
	}
	return indices, nil
}

func requireMALRankingHeaders(header []string) (malRankingHeaders, error) {
	columns := headerIndex(header)
	indices := malRankingHeaders{}
	for name, target := range map[string]*int{
		"id": &indices.id, "mean": &indices.mean, "num_scoring_users": &indices.numScoringUsers,
	} {
		index, found := columns[name]
		if !found {
			return malRankingHeaders{}, fmt.Errorf("rankings are missing required column %q", name)
		}
		*target = index
	}
	return indices, nil
}

func headerIndex(header []string) map[string]int {
	result := make(map[string]int, len(header))
	for index, name := range header {
		result[strings.TrimSpace(name)] = index
	}
	return result
}

func fieldAt(row []string, index int) string {
	if index < 0 || index >= len(row) {
		return ""
	}
	return row[index]
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

var archiveRatingTitle = regexp.MustCompile(`(?i)^(\[|\(C[0-9]+|\(COMIC|\(Reitaisai)`)

func (s *Store) UpsertMangaRatings(ctx context.Context, ratings []MangaRating) error {
	if len(ratings) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin rating update: %w", err)
	}
	defer tx.Rollback()
	statement, err := tx.PrepareContext(ctx, `INSERT INTO manga_ratings(connector,manga_id,rating,rating_count,matched_title,mal_id,source_url,match_status,catalog_sha256,ranking_sha256,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id) DO UPDATE SET rating=excluded.rating,rating_count=excluded.rating_count,
matched_title=excluded.matched_title,mal_id=excluded.mal_id,source_url=excluded.source_url,match_status=excluded.match_status,
catalog_sha256=excluded.catalog_sha256,ranking_sha256=excluded.ranking_sha256,updated_at=excluded.updated_at`)
	if err != nil {
		return fmt.Errorf("prepare rating update: %w", err)
	}
	defer statement.Close()
	for _, rating := range ratings {
		updatedAt := rating.UpdatedAt.UTC().Unix()
		if rating.UpdatedAt.IsZero() {
			updatedAt = time.Now().UTC().Unix()
		}
		if _, err := statement.ExecContext(ctx, rating.Connector, rating.MangaID, nullableFloat(rating.Rating), nullableInt64(rating.RatingCount), rating.MatchedTitle, rating.MALID, safeRatingURL(rating.SourceURL), rating.MatchStatus, rating.CatalogSHA256, rating.RankingSHA256, updatedAt); err != nil {
			return fmt.Errorf("save rating for %s/%s: %w", rating.Connector, rating.MangaID, err)
		}
	}
	return tx.Commit()
}

func (s *Store) ListMangaRatingTargets(ctx context.Context) ([]MangaRatingTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.connector,b.manga_id,b.title,r.rating,r.rating_count,r.matched_title,r.mal_id,r.source_url,r.match_status,r.catalog_sha256,r.ranking_sha256
FROM bookmarks b LEFT JOIN manga_ratings r ON r.connector=b.connector AND r.manga_id=b.manga_id ORDER BY b.connector,b.manga_id`)
	if err != nil {
		return nil, fmt.Errorf("list rating targets: %w", err)
	}
	defer rows.Close()
	targets := make([]MangaRatingTarget, 0)
	for rows.Next() {
		var target MangaRatingTarget
		var rating sql.NullFloat64
		var ratingCount sql.NullInt64
		var matchedTitle, malID, sourceURL, matchStatus, catalogHash, rankingHash sql.NullString
		if err := rows.Scan(&target.Connector, &target.MangaID, &target.Title, &rating, &ratingCount, &matchedTitle, &malID, &sourceURL, &matchStatus, &catalogHash, &rankingHash); err != nil {
			return nil, fmt.Errorf("read rating target: %w", err)
		}
		if rating.Valid {
			target.Rating = &rating.Float64
		}
		if ratingCount.Valid {
			target.RatingCount = &ratingCount.Int64
		}
		target.MatchedTitle = matchedTitle.String
		target.MALID = malID.String
		target.SourceURL = sourceURL.String
		target.MatchStatus = matchStatus.String
		target.CatalogSHA256 = catalogHash.String
		target.RankingSHA256 = rankingHash.String
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

func (s *Store) SaveMangaRatingDataset(ctx context.Context, dataset, etag, lastModified string, csvData []byte, fetchedAt time.Time) error {
	if len(csvData) == 0 || len(csvData) > maxRatingDatasetLen {
		return fmt.Errorf("dataset %q has invalid size %d", dataset, len(csvData))
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(csvData); err != nil {
		return fmt.Errorf("compress dataset %q: %w", dataset, err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("finish dataset compression %q: %w", dataset, err)
	}
	hash := sha256.Sum256(csvData)
	if fetchedAt.IsZero() {
		fetchedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO manga_rating_dataset_cache(dataset,etag,last_modified,sha256,compressed_csv,fetched_at)
VALUES(?,?,?,?,?,?) ON CONFLICT(dataset) DO UPDATE SET etag=excluded.etag,last_modified=excluded.last_modified,sha256=excluded.sha256,compressed_csv=excluded.compressed_csv,fetched_at=excluded.fetched_at`, dataset, etag, lastModified, hex.EncodeToString(hash[:]), compressed.Bytes(), fetchedAt.UTC().Unix())
	if err != nil {
		return fmt.Errorf("save dataset cache %q: %w", dataset, err)
	}
	return nil
}

// MangaRatingDatasetHashes returns only the stored checksums. Refresh can use
// these to skip already checked titles without decompressing the dataset cache.
func (s *Store) MangaRatingDatasetHashes(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT dataset,sha256 FROM manga_rating_dataset_cache`)
	if err != nil {
		return nil, fmt.Errorf("list rating dataset checksums: %w", err)
	}
	defer rows.Close()
	hashes := make(map[string]string, 2)
	for rows.Next() {
		var dataset, hash string
		if err := rows.Scan(&dataset, &hash); err != nil {
			return nil, fmt.Errorf("read rating dataset checksum: %w", err)
		}
		hashes[dataset] = hash
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rating dataset checksums: %w", err)
	}
	return hashes, nil
}

func (s *Store) MangaRatingDataset(ctx context.Context, dataset string) (MangaRatingDatasetCache, bool, error) {
	var result MangaRatingDatasetCache
	var compressed []byte
	var fetchedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT dataset,etag,last_modified,sha256,compressed_csv,fetched_at FROM manga_rating_dataset_cache WHERE dataset=?`, dataset).
		Scan(&result.Dataset, &result.ETag, &result.LastModified, &result.SHA256, &compressed, &fetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return MangaRatingDatasetCache{}, false, nil
	}
	if err != nil {
		return MangaRatingDatasetCache{}, false, fmt.Errorf("load dataset cache %q: %w", dataset, err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return MangaRatingDatasetCache{}, false, fmt.Errorf("decompress cached dataset %q: %w", dataset, err)
	}
	data, err := io.ReadAll(io.LimitReader(reader, maxRatingDatasetLen+1))
	closeErr := reader.Close()
	if err != nil {
		return MangaRatingDatasetCache{}, false, fmt.Errorf("read cached dataset %q: %w", dataset, err)
	}
	if closeErr != nil {
		return MangaRatingDatasetCache{}, false, fmt.Errorf("finish cached dataset %q: %w", dataset, closeErr)
	}
	if len(data) == 0 || len(data) > maxRatingDatasetLen {
		return MangaRatingDatasetCache{}, false, fmt.Errorf("cached dataset %q has invalid size %d", dataset, len(data))
	}
	hash := sha256.Sum256(data)
	if hex.EncodeToString(hash[:]) != result.SHA256 {
		return MangaRatingDatasetCache{}, false, fmt.Errorf("cached dataset %q failed its SHA-256 check", dataset)
	}
	result.CSV = data
	result.FetchedAt = time.Unix(fetchedAt, 0).UTC()
	return result, true, nil
}

func (s *Store) SetMangaRatingRefreshState(ctx context.Context, state MangaRatingRefreshState) error {
	var startedAt, updatedAt any
	if !state.StartedAt.IsZero() {
		startedAt = state.StartedAt.UTC().Unix()
	}
	if !state.UpdatedAt.IsZero() {
		updatedAt = state.UpdatedAt.UTC().Unix()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO manga_rating_refresh_state(singleton,state,started_at,updated_at,total,matched,unmatched,failed,last_error)
VALUES(1,?,?,?,?,?,?,?,?) ON CONFLICT(singleton) DO UPDATE SET state=excluded.state,started_at=excluded.started_at,updated_at=excluded.updated_at,
total=excluded.total,matched=excluded.matched,unmatched=excluded.unmatched,failed=excluded.failed,last_error=excluded.last_error`, state.State, startedAt, updatedAt, state.Total, state.Matched, state.Unmatched, state.Failed, state.LastError)
	if err != nil {
		return fmt.Errorf("save rating refresh state: %w", err)
	}
	return nil
}

func (s *Store) MangaRatingRefreshStatus(ctx context.Context) (MangaRatingRefreshState, error) {
	var state MangaRatingRefreshState
	var startedAt, updatedAt sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT state,started_at,updated_at,total,matched,unmatched,failed,last_error FROM manga_rating_refresh_state WHERE singleton=1`).
		Scan(&state.State, &startedAt, &updatedAt, &state.Total, &state.Matched, &state.Unmatched, &state.Failed, &state.LastError)
	if err != nil {
		return state, fmt.Errorf("load rating refresh state: %w", err)
	}
	if startedAt.Valid && startedAt.Int64 > 0 {
		state.StartedAt = time.Unix(startedAt.Int64, 0).UTC()
	}
	if updatedAt.Valid && updatedAt.Int64 > 0 {
		state.UpdatedAt = time.Unix(updatedAt.Int64, 0).UTC()
	}
	return state, nil
}

func (s *Store) ImportMangaRatingsPartialCSV(ctx context.Context, source io.Reader, importedAt time.Time) (MangaRatingImportSummary, error) {
	var summary MangaRatingImportSummary
	if source == nil {
		return summary, errors.New("partial rating CSV is required")
	}
	cachedResolver := s.cachedMALRatingResolver(ctx)
	reader := csv.NewReader(source)
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return summary, fmt.Errorf("read partial rating CSV header: %w", err)
	}
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\ufeff")
	}
	columns := headerIndex(header)
	for _, required := range []string{"Original title", "MAL score / 10", "Matched catalog title", "MAL rating count (if reported)", "Match status", "Source URL"} {
		if _, found := columns[required]; !found {
			return summary, fmt.Errorf("partial rating CSV is missing required column %q", required)
		}
	}
	indices := map[string]int{
		"title": columns["Original title"], "rating": columns["MAL score / 10"],
		"matched": columns["Matched catalog title"], "count": columns["MAL rating count (if reported)"],
		"status": columns["Match status"], "source": columns["Source URL"],
	}
	if index, found := columns["MAL ID"]; found {
		indices["malID"] = index
	}
	candidates := make(map[string]MangaRating)
	conflicted := make(map[string]struct{})
	for {
		row, readErr := reader.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return summary, fmt.Errorf("read partial rating CSV row: %w", readErr)
		}
		summary.Rows++
		status := strings.TrimSpace(fieldAt(row, indices["status"]))
		if !strings.EqualFold(status, "Verified") && !strings.EqualFold(status, "Verified alias") {
			summary.Skipped++
			continue
		}
		summary.VerifiedRows++
		score, parseErr := strconv.ParseFloat(strings.TrimSpace(fieldAt(row, indices["rating"])), 64)
		if parseErr != nil || math.IsNaN(score) || math.IsInf(score, 0) || score <= 0 || score > 10 {
			summary.Invalid++
			continue
		}
		title := strings.TrimSpace(fieldAt(row, indices["title"]))
		key := NormalizeRatingTitle(title)
		if key == "" {
			summary.Invalid++
			continue
		}
		countText := strings.TrimSpace(fieldAt(row, indices["count"]))
		var count *int64
		if countText != "" {
			if parsed, countErr := strconv.ParseInt(countText, 10, 64); countErr == nil && parsed >= 0 {
				count = &parsed
			}
		}
		malID := ""
		if malIDIndex, found := indices["malID"]; found {
			malID = strings.TrimSpace(fieldAt(row, malIDIndex))
		}
		if !validMALID(malID) {
			malID = ""
		}
	matchedTitle := strings.TrimSpace(fieldAt(row, indices["matched"]))
		if malID == "" && cachedResolver != nil {
			for _, candidate := range []string{matchedTitle, title} {
				if candidate == "" {
					continue
				}
				if resolved := cachedResolver.Resolve(candidate); resolved.MALID != "" {
					malID = resolved.MALID
					break
				}
			}
		}
		record := MangaRating{
			Rating: &score, RatingCount: count,
			MatchedTitle: matchedTitle,
			MALID:        malID, SourceURL: safeRatingURL(strings.TrimSpace(fieldAt(row, indices["source"]))),
			MatchStatus: status, UpdatedAt: importedAt.UTC(),
		}
		if malID != "" && record.SourceURL == "" {
			record.SourceURL = "https://myanimelist.net/manga/" + url.PathEscape(malID)
		}
		if previous, found := candidates[key]; found && !sameImportedRating(previous, record) {
			conflicted[key] = struct{}{}
		} else {
			candidates[key] = record
		}
	}
	for key := range conflicted {
		delete(candidates, key)
	}
	summary.Conflicts = len(conflicted)
	if importedAt.IsZero() {
		importedAt = time.Now().UTC()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return summary, fmt.Errorf("begin partial rating import: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT connector,manga_id,title FROM bookmarks`)
	if err != nil {
		return summary, fmt.Errorf("list bookmarks for partial ratings: %w", err)
	}
	bookmarkIDs := make(map[string][]MangaRatingTarget)
	for rows.Next() {
		var target MangaRatingTarget
		if err := rows.Scan(&target.Connector, &target.MangaID, &target.Title); err != nil {
			_ = rows.Close()
			return summary, fmt.Errorf("read bookmark for partial ratings: %w", err)
		}
		key := NormalizeRatingTitle(target.Title)
		if key != "" {
			bookmarkIDs[key] = append(bookmarkIDs[key], target)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return summary, fmt.Errorf("iterate bookmarks for partial ratings: %w", err)
	}
	if err := rows.Close(); err != nil {
		return summary, fmt.Errorf("close bookmark list for partial ratings: %w", err)
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO manga_ratings(connector,manga_id,rating,rating_count,matched_title,mal_id,source_url,match_status,updated_at)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(connector,manga_id) DO UPDATE SET rating=excluded.rating,rating_count=excluded.rating_count,
matched_title=excluded.matched_title,mal_id=excluded.mal_id,source_url=excluded.source_url,match_status=excluded.match_status,updated_at=excluded.updated_at`)
	if err != nil {
		return summary, fmt.Errorf("prepare partial rating import: %w", err)
	}
	defer statement.Close()
	for key, record := range candidates {
		matches := bookmarkIDs[key]
		if len(matches) == 0 {
			summary.Unmatched++
			continue
		}
		for _, target := range matches {
			record.Connector = target.Connector
			record.MangaID = target.MangaID
			if _, err := statement.ExecContext(ctx, record.Connector, record.MangaID, nullableFloat(record.Rating), nullableInt64(record.RatingCount), record.MatchedTitle, record.MALID, record.SourceURL, record.MatchStatus, importedAt.UTC().Unix()); err != nil {
				return summary, fmt.Errorf("import rating for %s/%s: %w", record.Connector, record.MangaID, err)
			}
			summary.Imported++
		}
	}
	if err := tx.Commit(); err != nil {
		return summary, fmt.Errorf("commit partial rating import: %w", err)
	}
	return summary, nil
}

func (s *Store) cachedMALRatingResolver(ctx context.Context) *MALRatingResolver {
	catalog, catalogFound, catalogErr := s.MangaRatingDataset(ctx, MALCatalogDataset)
	rankings, rankingsFound, rankingsErr := s.MangaRatingDataset(ctx, MALRankingDataset)
	if catalogErr != nil || rankingsErr != nil || !catalogFound || !rankingsFound {
		return nil
	}
	resolver, err := ParseMALRatingDatasets(bytes.NewReader(catalog.CSV), bytes.NewReader(rankings.CSV))
	if err != nil {
		return nil
	}
	return resolver
}

func nullableFloat(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func safeRatingURL(value string) string {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}

func validMALID(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func sameImportedRating(left, right MangaRating) bool {
	if left.Rating == nil || right.Rating == nil || *left.Rating != *right.Rating || left.MatchedTitle != right.MatchedTitle || left.MALID != right.MALID || left.SourceURL != right.SourceURL || !strings.EqualFold(left.MatchStatus, right.MatchStatus) {
		return false
	}
	if left.RatingCount == nil || right.RatingCount == nil {
		return left.RatingCount == nil && right.RatingCount == nil
	}
	return *left.RatingCount == *right.RatingCount
}
