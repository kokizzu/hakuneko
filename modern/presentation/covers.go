package presentation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/kokizzu/hakuneko-modern/model"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	coverCacheVersion    = "cover-v3"
	maxCoverWidth        = 320
	maxCoverHeight       = 480
	maxCoverSourcePixels = 50_000_000
	coverJPEGQuality     = 78
	coverCacheTTL        = 24 * time.Hour
	coverFailureCacheTTL = 2 * time.Minute
)

type coverCacheJob struct {
	done      chan struct{}
	err       error
	expiresAt time.Time
}

func (s *Server) getMangaCover(c *fiber.Ctx) error {
	connector := strings.ToLower(strings.TrimSpace(c.Query("connector")))
	mangaID := strings.TrimSpace(c.Query("mangaId"))
	chapterID := strings.TrimSpace(c.Query("chapterId"))
	titleKey := strings.TrimSpace(c.Query("titleKey"))
	if connector == "" || mangaID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "connector and mangaId are required")
	}
	if s.store == nil || s.scanner == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "cover service is unavailable")
	}
	bookmark, err := s.store.GetBookmark(c.Context(), connector, mangaID)
	if errors.Is(err, sql.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "bookmark not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	cacheChapterKey := chapterID
	if titleKey != "" {
		cacheChapterKey += "\x00title-key:" + titleKey
	}
	cachePath, cacheKey := s.mangaCoverCachePath(connector, mangaID, cacheChapterKey)
	if err := s.ensureMangaCoverCached(c.Context(), cacheKey, cachePath, bookmark, chapterID, titleKey); err != nil {
		if coverSourceMissing(err) {
			if removeErr := os.Remove(cachePath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("remove stale cover: %v", removeErr))
			}
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		}
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
	c.Set(fiber.HeaderContentType, "image/jpeg")
	c.Set(fiber.HeaderCacheControl, "private, no-cache")
	return c.SendFile(cachePath)
}

func (s *Server) invalidateMangaCoverAfterAdFilter(item model.ExistingChapter, removedPages int) {
	if removedPages <= 0 {
		return
	}
	if err := InvalidateMangaCoverCache(s.databasePath, item.Connector, item.MangaID); err != nil {
		logger := s.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("invalidate cached manga cover after ad-page removal", "connector", item.Connector, "error", err)
	}
}

func coverSourceMissing(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "not supported by the go app") ||
		strings.Contains(message, "no chapters are available") ||
		strings.Contains(message, "no longer available") ||
		strings.Contains(message, "not found") ||
		strings.Contains(message, "http 404") ||
		strings.Contains(message, "status code 404") ||
		strings.Contains(message, "status 404")
}

func (s *Server) mangaCoverCachePath(connector, mangaID, chapterID string) (string, string) {
	return mangaCoverCachePath(s.coverCacheDir, connector, mangaID, chapterID)
}

func mangaCoverCachePath(cacheDirectory, connector, mangaID, chapterID string) (string, string) {
	key := strings.Join([]string{coverCacheVersion, connector, mangaID, chapterID}, "\x00")
	digest := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(digest[:])
	return filepath.Join(cacheDirectory, name[:2], name, "cover.jpg"), name
}

// InvalidateMangaCoverCache removes the cached first-chapter thumbnail after a
// downloaded archive is changed by a confirmed-ad cleanup.
func InvalidateMangaCoverCache(databasePath, connector, mangaID string) error {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(connector) == "" || strings.TrimSpace(mangaID) == "" {
		return errors.New("database path, connector, and manga ID are required to invalidate a cover")
	}
	cachePath, _ := mangaCoverCachePath(filepath.Join(filepath.Dir(databasePath), "covers"), connector, mangaID, "")
	if err := os.Remove(cachePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Server) ensureMangaCoverCached(ctx context.Context, key, cachePath string, bookmark model.Bookmark, chapterID, titleKey string) error {
	if info, err := os.Stat(cachePath); err == nil && coverCacheFresh(info, time.Now()) {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect cover cache: %w", err)
	}

	s.coverMu.Lock()
	if s.coverJobs == nil {
		s.coverJobs = make(map[string]*coverCacheJob)
	}
	for oldKey, job := range s.coverJobs {
		if job != nil && !job.expiresAt.IsZero() && !time.Now().Before(job.expiresAt) {
			delete(s.coverJobs, oldKey)
		}
	}
	if current := s.coverJobs[key]; current != nil {
		done := current.done
		s.coverMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
		if current.err != nil {
			return current.err
		}
		if info, err := os.Stat(cachePath); err == nil && coverCacheFresh(info, time.Now()) {
			return nil
		}
		return errors.New("cover generation completed without a cached image")
	}
	job := &coverCacheJob{done: make(chan struct{})}
	s.coverJobs[key] = job
	if s.coverSem == nil {
		s.coverSem = make(chan struct{}, 4)
	}
	semaphore := s.coverSem
	s.coverMu.Unlock()

	select {
	case semaphore <- struct{}{}:
		defer func() { <-semaphore }()
	case <-ctx.Done():
		err := ctx.Err()
		s.finishCoverJob(key, job, err)
		return err
	}

	requestContext, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	data, err := s.scanner.FetchMangaChapterCoverImage(requestContext, bookmark, chapterID, titleKey)
	if err == nil {
		var encoded []byte
		encoded, err = encodeCoverJPEG(data)
		if err == nil {
			err = writeCachedCover(cachePath, encoded)
		}
	}
	s.finishCoverJob(key, job, err)
	return err
}

func coverCacheFresh(info os.FileInfo, now time.Time) bool {
	if info == nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	age := now.Sub(info.ModTime())
	return age >= 0 && age < coverCacheTTL
}

func (s *Server) finishCoverJob(key string, job *coverCacheJob, err error) {
	s.coverMu.Lock()
	defer s.coverMu.Unlock()
	job.err = err
	if err == nil {
		delete(s.coverJobs, key)
	} else {
		job.expiresAt = time.Now().Add(coverFailureCacheTTL)
	}
	close(job.done)
}

func writeCachedCover(cachePath string, data []byte) error {
	directory := filepath.Dir(cachePath)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create cover cache directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".cover-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary cover: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("set cover permissions: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write cover: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("sync cover: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close cover: %w", err)
	}
	if err := os.Rename(temporaryPath, cachePath); err != nil {
		return fmt.Errorf("publish cover: %w", err)
	}
	return nil
}

func encodeCoverJPEG(data []byte) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode cover dimensions: %w", err)
	}
	if !coverSourceDimensionsAllowed(config.Width, config.Height) {
		return nil, fmt.Errorf("cover dimensions %dx%d exceed the supported image limit", config.Width, config.Height)
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode cover image: %w", err)
	}
	source = cropTallCover(source)
	bounds := source.Bounds()
	width, height := coverDimensions(bounds.Dx(), bounds.Dy())
	resized := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(resized, resized.Bounds(), source, bounds, draw.Over, nil)
	var output bytes.Buffer
	if err := jpeg.Encode(&output, resized, &jpeg.Options{Quality: coverJPEGQuality}); err != nil {
		return nil, fmt.Errorf("encode cover JPEG: %w", err)
	}
	return output.Bytes(), nil
}

func coverSourceDimensionsAllowed(width, height int) bool {
	return width > 0 && height > 0 && int64(width)*int64(height) <= maxCoverSourcePixels
}

func cropTallCover(source image.Image) image.Image {
	bounds := source.Bounds()
	targetHeight := int(float64(bounds.Dx()) * float64(maxCoverHeight) / float64(maxCoverWidth))
	if bounds.Dx() <= 0 || bounds.Dy() <= targetHeight || targetHeight <= 0 {
		return source
	}
	cropped := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), targetHeight))
	draw.Draw(cropped, cropped.Bounds(), source, bounds.Min, draw.Src)
	return cropped
}

func coverDimensions(width, height int) (int, int) {
	scale := 1.0
	if width > maxCoverWidth {
		scale = min(scale, float64(maxCoverWidth)/float64(width))
	}
	if height > maxCoverHeight {
		scale = min(scale, float64(maxCoverHeight)/float64(height))
	}
	return max(1, int(float64(width)*scale+0.5)), max(1, int(float64(height)*scale+0.5))
}
