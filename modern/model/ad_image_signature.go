package model

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

type AdImageSignature struct {
	SHA256         string    `json:"sha256"`
	ByteSize       int64     `json:"byteSize"`
	PerceptualAlgo string    `json:"perceptualAlgorithm"`
	PerceptualHash string    `json:"perceptualHash"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	Format         string    `json:"format"`
	Classification string    `json:"classification"`
	Description    string    `json:"description,omitempty"`
	Source         string    `json:"source,omitempty"`
	CopyPath       string    `json:"copyPath,omitempty"`
	CreatedAt      time.Time `json:"createdAt,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt,omitempty"`
}

type AdImageRestoreManifest struct {
	FormatVersion int                   `json:"formatVersion"`
	UpdatedAt     time.Time             `json:"updatedAt"`
	KnownAds      []AdImageRestoreKnown `json:"knownAds"`
	RemovedPages  []AdImageRemovedPage  `json:"removedPages"`
}

type AdImageRestoreKnown struct {
	SHA256         string    `json:"sha256"`
	ByteSize       int64     `json:"byteSize"`
	PerceptualAlgo string    `json:"perceptualAlgorithm"`
	PerceptualHash string    `json:"perceptualHash"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	Format         string    `json:"format"`
	Classification string    `json:"classification"`
	Description    string    `json:"description"`
	Source         string    `json:"source,omitempty"`
	Evidence       string    `json:"evidence"`
	CopyPath       string    `json:"copyPath"`
	RecordedAt     time.Time `json:"recordedAt"`
}

type AdImageRemovedPage struct {
	ArchivePath        string    `json:"archivePath"`
	ArchiveSHA256      string    `json:"archiveSha256"`
	ArchiveAfterSHA256 string    `json:"archiveAfterSha256"`
	EntryName          string    `json:"entryName"`
	EntryIndex         int       `json:"entryIndex"`
	EntryCRC32         uint32    `json:"entryCrc32"`
	ImageSHA256        string    `json:"imageSha256"`
	CopyPath           string    `json:"copyPath"`
	RemovedAt          time.Time `json:"removedAt"`
}

func (s *Store) SaveAdImageSignature(ctx context.Context, signature AdImageSignature) error {
	signature.SHA256 = strings.ToLower(strings.TrimSpace(signature.SHA256))
	signature.PerceptualHash = strings.ToLower(strings.TrimSpace(signature.PerceptualHash))
	signature.PerceptualAlgo = strings.ToLower(strings.TrimSpace(signature.PerceptualAlgo))
	signature.Format = strings.ToLower(strings.TrimSpace(signature.Format))
	signature.Classification = strings.ToLower(strings.TrimSpace(signature.Classification))
	if !isHexString(signature.SHA256, 64) {
		return errors.New("ad image signature requires a 64-character SHA-256")
	}
	if !isHexString(signature.PerceptualHash, 16) {
		return errors.New("ad image signature requires a 16-character perceptual hash")
	}
	if signature.ByteSize < 0 {
		return errors.New("ad image signature byte size cannot be negative")
	}
	if signature.PerceptualAlgo == "" {
		signature.PerceptualAlgo = "phash64-v1"
	}
	if signature.PerceptualAlgo != "phash64-v1" {
		return fmt.Errorf("unsupported perceptual hash algorithm %q", signature.PerceptualAlgo)
	}
	if signature.Width <= 0 || signature.Height <= 0 {
		return errors.New("ad image signature requires positive image dimensions")
	}
	switch signature.Classification {
	case "candidate", "confirmed-ad", "not-ad":
	default:
		return fmt.Errorf("unsupported ad image classification %q", signature.Classification)
	}
	now := time.Now().UTC()
	if signature.CreatedAt.IsZero() {
		signature.CreatedAt = now
	}
	if signature.UpdatedAt.IsZero() {
		signature.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ad_image_signatures(
sha256,byte_size,perceptual_algorithm,perceptual_hash,width,height,format,classification,description,source,copy_path,created_at,updated_at
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(sha256) DO UPDATE SET
byte_size=excluded.byte_size,
perceptual_algorithm=excluded.perceptual_algorithm,
perceptual_hash=excluded.perceptual_hash,
width=excluded.width,
height=excluded.height,
format=excluded.format,
classification=CASE
  WHEN ad_image_signatures.classification='confirmed-ad' AND excluded.classification='candidate'
  THEN ad_image_signatures.classification ELSE excluded.classification END,
description=CASE WHEN excluded.description!='' THEN excluded.description ELSE ad_image_signatures.description END,
source=CASE WHEN excluded.source!='' THEN excluded.source ELSE ad_image_signatures.source END,
copy_path=CASE WHEN excluded.copy_path!='' THEN excluded.copy_path ELSE ad_image_signatures.copy_path END,
updated_at=excluded.updated_at`,
		signature.SHA256,
		signature.ByteSize,
		signature.PerceptualAlgo,
		signature.PerceptualHash,
		signature.Width,
		signature.Height,
		signature.Format,
		signature.Classification,
		signature.Description,
		signature.Source,
		signature.CopyPath,
		signature.CreatedAt.UTC().Unix(),
		signature.UpdatedAt.UTC().Unix(),
	)
	if err != nil {
		return fmt.Errorf("save ad image signature: %w", err)
	}
	return nil
}

func (s *Store) ListAdImageSignatures(ctx context.Context, classification string) ([]AdImageSignature, error) {
	classification = strings.ToLower(strings.TrimSpace(classification))
	query := `SELECT sha256,byte_size,perceptual_algorithm,perceptual_hash,width,height,format,classification,description,source,copy_path,created_at,updated_at FROM ad_image_signatures`
	args := []any{}
	if classification != "" {
		query += ` WHERE classification=?`
		args = append(args, classification)
	}
	query += ` ORDER BY sha256`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list ad image signatures: %w", err)
	}
	defer rows.Close()

	signatures := make([]AdImageSignature, 0)
	for rows.Next() {
		var signature AdImageSignature
		var createdAt, updatedAt int64
		if err := rows.Scan(&signature.SHA256, &signature.ByteSize, &signature.PerceptualAlgo, &signature.PerceptualHash, &signature.Width, &signature.Height, &signature.Format, &signature.Classification, &signature.Description, &signature.Source, &signature.CopyPath, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan ad image signature: %w", err)
		}
		signature.CreatedAt = time.Unix(createdAt, 0).UTC()
		signature.UpdatedAt = time.Unix(updatedAt, 0).UTC()
		signatures = append(signatures, signature)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ad image signatures: %w", err)
	}
	return signatures, nil
}

func isHexString(value string, length int) bool {
	if len(value) != length {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
