package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type register struct {
	GeneratedAt string        `json:"generatedAt"`
	Rows        []registerRow `json:"rows"`
}

type registerRow struct {
	ArchivePath           string          `json:"archivePath"`
	InventoryError        json.RawMessage `json:"inventoryError"`
	SourceAvailability    json.RawMessage `json:"sourceAvailability"`
	RetrievalPermission   json.RawMessage `json:"retrievalPermission"`
	OrderedPageEvidence   json.RawMessage `json:"orderedPageEvidence"`
	FormatDecoderEvidence json.RawMessage `json:"formatDecoderEvidence"`
}

type report struct {
	SchemaVersion       int           `json:"schemaVersion"`
	GeneratedAt         time.Time     `json:"generatedAt"`
	RegisterPath        string        `json:"registerPath"`
	RegisterGeneratedAt string        `json:"registerGeneratedAt"`
	RegisterSHA256      string        `json:"registerSha256"`
	ArchiveRoot         string        `json:"archiveRoot"`
	Summary             reportSummary `json:"summary"`
	Rows                []reviewedRow `json:"rows"`
}

type reportSummary struct {
	RowCount                       int            `json:"rowCount"`
	LocalArchiveAudits             int            `json:"localArchiveAudits"`
	SourceAvailabilityLevels       map[string]int `json:"sourceAvailabilityLevels"`
	RetrievalPermissionLevels      map[string]int `json:"retrievalPermissionLevels"`
	OrderedPageMappingLevels       map[string]int `json:"orderedPageMappingLevels"`
	ErrorClassEvidenceLevels       map[string]int `json:"errorClassEvidenceLevels"`
	ArchiveWritesPerformed         bool           `json:"archiveWritesPerformed"`
	FullChapterRetrievalPermission int            `json:"fullChapterRetrievalPermissionVerified"`
}

type reviewedRow struct {
	ArchivePath         string          `json:"archivePath"`
	RegisterRow         int             `json:"registerRow"`
	InventoryError      json.RawMessage `json:"inventoryError,omitempty"`
	SourceAvailability  fieldAssessment `json:"sourceAvailability"`
	RetrievalPermission fieldAssessment `json:"retrievalPermission"`
	OrderedPageMapping  fieldAssessment `json:"orderedPageMapping"`
	ErrorClass          fieldAssessment `json:"errorClass"`
	LocalArchive        localEvidence   `json:"localArchiveEvidence"`
}

type fieldAssessment struct {
	Level       string          `json:"evidenceLevel"`
	Value       json.RawMessage `json:"value,omitempty"`
	Basis       string          `json:"basis"`
	EvidenceRef []string        `json:"evidenceRefs"`
}

type localEvidence struct {
	Status                  string      `json:"status"`
	Bytes                   int64       `json:"bytes,omitempty"`
	Container               string      `json:"container,omitempty"`
	EntryCount              int         `json:"entryCount,omitempty"`
	ImageCount              int         `json:"imageCount,omitempty"`
	HTMLCount               int         `json:"htmlCount,omitempty"`
	EmptyCount              int         `json:"emptyCount,omitempty"`
	ImageNamedNonImageCount int         `json:"imageNamedNonImageCount,omitempty"`
	ReadFailures            []string    `json:"readFailures,omitempty"`
	PageEntryOrder          []pageEntry `json:"pageEntryOrder,omitempty"`
	NamedImageEntries       []pageEntry `json:"namedImageEntries,omitempty"`
	Detail                  string      `json:"detail,omitempty"`
}

type pageEntry struct {
	Name         string `json:"name"`
	Bytes        int64  `json:"bytes"`
	DetectedMIME string `json:"detectedMime"`
	ReadStatus   string `json:"readStatus"`
}

func main() {
	registerPath := flag.String("register", "", "path to the archive-error register JSON")
	reportPath := flag.String("report", "", "new report path; existing files are never overwritten")
	archiveRoot := flag.String("root", "/media/kyz/sshhlashtor/Manga", "root containing archivePath values")
	flag.Parse()
	if *registerPath == "" || *reportPath == "" {
		fmt.Fprintln(os.Stderr, "usage: audit-archive-error-register --register PATH --report NEW_PATH [--root PATH]")
		os.Exit(2)
	}
	input, err := os.ReadFile(*registerPath)
	if err != nil {
		fatal(err)
	}
	var source register
	if err := json.Unmarshal(input, &source); err != nil {
		fatal(fmt.Errorf("decode register: %w", err))
	}
	if len(source.Rows) == 0 {
		fatal(errors.New("register has no rows"))
	}
	root, err := filepath.Abs(*archiveRoot)
	if err != nil {
		fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		fatal(fmt.Errorf("resolve archive root: %w", err))
	}
	registerHash := sha256.Sum256(input)

	out := report{
		SchemaVersion:       1,
		GeneratedAt:         time.Now().UTC(),
		RegisterPath:        *registerPath,
		RegisterGeneratedAt: source.GeneratedAt,
		RegisterSHA256:      hex.EncodeToString(registerHash[:]),
		ArchiveRoot:         root,
		Rows:                make([]reviewedRow, 0, len(source.Rows)),
		Summary: reportSummary{
			SourceAvailabilityLevels:  make(map[string]int),
			RetrievalPermissionLevels: make(map[string]int),
			OrderedPageMappingLevels:  make(map[string]int),
			ErrorClassEvidenceLevels:  make(map[string]int),
		},
	}
	for i, row := range source.Rows {
		if strings.TrimSpace(row.ArchivePath) == "" {
			fatal(fmt.Errorf("register row %d has an empty archivePath", i))
		}
		local := inspectArchive(root, row.ArchivePath)
		sourceAssessment := assessSourceAvailability(row.SourceAvailability)
		permissionAssessment := assessRetrievalPermission(row.RetrievalPermission)
		orderAssessment := assessOrderedPageMapping(row.OrderedPageEvidence)
		classAssessment := assessErrorClass(row.InventoryError, row.FormatDecoderEvidence, local)
		sourceAssessment.EvidenceRef = evidenceRefs(*registerPath, i, "sourceAvailability", row.SourceAvailability)
		permissionAssessment.EvidenceRef = evidenceRefs(*registerPath, i, "retrievalPermission", row.RetrievalPermission)
		orderAssessment.EvidenceRef = evidenceRefs(*registerPath, i, "orderedPageEvidence", row.OrderedPageEvidence)
		classAssessment.EvidenceRef = evidenceRefs(*registerPath, i, "formatDecoderEvidence", row.FormatDecoderEvidence)
		if local.Status != "rejected-path" {
			archiveRef, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(row.ArchivePath)))
			if err == nil {
				classAssessment.EvidenceRef = append(classAssessment.EvidenceRef, archiveRef)
			}
		}
		out.Rows = append(out.Rows, reviewedRow{
			ArchivePath:         row.ArchivePath,
			RegisterRow:         i,
			InventoryError:      row.InventoryError,
			SourceAvailability:  sourceAssessment,
			RetrievalPermission: permissionAssessment,
			OrderedPageMapping:  orderAssessment,
			ErrorClass:          classAssessment,
			LocalArchive:        local,
		})
		out.Summary.SourceAvailabilityLevels[sourceAssessment.Level]++
		out.Summary.RetrievalPermissionLevels[permissionAssessment.Level]++
		out.Summary.OrderedPageMappingLevels[orderAssessment.Level]++
		out.Summary.ErrorClassEvidenceLevels[classAssessment.Level]++
		if local.Status != "missing" && local.Status != "rejected-path" && local.Status != "unreadable" {
			out.Summary.LocalArchiveAudits++
		}
		if permissionAssessment.Level == "full-chapter-retrieval-verified" {
			out.Summary.FullChapterRetrievalPermission++
		}
	}
	out.Summary.RowCount = len(out.Rows)
	if err := writeReport(*reportPath, out); err != nil {
		fatal(err)
	}
	fmt.Printf("wrote %s: rows=%d local-audits=%d full-chapter-permissions=%d archive-writes=0\n", *reportPath, out.Summary.RowCount, out.Summary.LocalArchiveAudits, out.Summary.FullChapterRetrievalPermission)
}

func inspectArchive(root, relativePath string) localEvidence {
	rel := filepath.Clean(filepath.FromSlash(relativePath))
	if filepath.IsAbs(rel) || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return localEvidence{Status: "rejected-path", Detail: "archivePath must remain relative to the configured archive root"}
	}
	path := filepath.Join(root, rel)
	abs, err := filepath.Abs(path)
	if err != nil {
		return localEvidence{Status: "unreadable", Detail: err.Error()}
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return localEvidence{Status: "missing", Detail: "exact archive path does not exist"}
		}
		return localEvidence{Status: "unreadable", Detail: err.Error()}
	}
	relToRoot, err := filepath.Rel(root, resolved)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
		return localEvidence{Status: "rejected-path", Detail: "resolved archive path escapes the configured root"}
	}
	return inspectArchiveFile(resolved)
}

func inspectArchiveFile(path string) localEvidence {
	info, err := os.Stat(path)
	if err != nil {
		return localEvidence{Status: "unreadable", Detail: err.Error()}
	}
	result := localEvidence{Bytes: info.Size()}
	if info.Size() == 0 {
		result.Status = "zero-byte-file"
		result.Detail = "exact local file is zero bytes; no archive container or page entries exist"
		return result
	}
	f, err := os.Open(path)
	if err != nil {
		result.Status = "unreadable"
		result.Detail = err.Error()
		return result
	}
	var magic [8]byte
	n, readErr := io.ReadFull(f, magic[:])
	_ = f.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		result.Status = "unreadable"
		result.Detail = readErr.Error()
		return result
	}
	if n >= 7 && bytes.Equal(magic[:7], []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x00}) {
		result.Status = "rar-signature-present"
		result.Container = "rar4"
		result.Detail = "RAR4 signature verified; this tool does not decode RAR, so any existing exact-path 7z evidence must be used for integrity"
		return result
	}
	if n >= 8 && bytes.Equal(magic[:8], []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x01, 0x00}) {
		result.Status = "rar-signature-present"
		result.Container = "rar5"
		result.Detail = "RAR5 signature verified; this tool does not decode RAR, so any existing exact-path 7z evidence must be used for integrity"
		return result
	}

	zr, err := zip.OpenReader(path)
	if err != nil {
		result.Status = "unrecognized-container"
		result.Detail = "not readable as ZIP by Go archive/zip; no corruption or alternate-format conclusion is inferred from this result"
		return result
	}
	defer zr.Close()
	result.Container = "zip"
	result.Status = "zip-integrity-passed"
	result.ReadFailures = []string{}
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		result.EntryCount++
		opened, err := entry.Open()
		if err != nil {
			result.ReadFailures = append(result.ReadFailures, entry.Name+": "+err.Error())
			continue
		}
		var prefix [512]byte
		readCount, prefixErr := io.ReadFull(opened, prefix[:])
		if prefixErr != nil && !errors.Is(prefixErr, io.EOF) && !errors.Is(prefixErr, io.ErrUnexpectedEOF) {
			result.ReadFailures = append(result.ReadFailures, entry.Name+": "+prefixErr.Error())
			_ = opened.Close()
			continue
		}
		rest, tailErr := io.Copy(io.Discard, opened)
		if tailErr == nil {
			tailErr = opened.Close()
		}
		if tailErr != nil {
			result.ReadFailures = append(result.ReadFailures, entry.Name+": "+tailErr.Error())
			continue
		}
		length := int64(readCount) + rest
		mime := "application/x-empty"
		if readCount > 0 {
			mime = http.DetectContentType(prefix[:readCount])
		}
		readStatus := "full-entry-read-and-CRC-checked"
		item := pageEntry{Name: entry.Name, Bytes: length, DetectedMIME: mime, ReadStatus: readStatus}
		if isImageMIME(mime) {
			result.ImageCount++
			result.PageEntryOrder = append(result.PageEntryOrder, item)
		} else if mime == "text/html; charset=utf-8" || strings.HasPrefix(mime, "text/html") {
			result.HTMLCount++
		}
		if length == 0 {
			result.EmptyCount++
		}
		if looksLikeImageName(entry.Name) {
			result.NamedImageEntries = append(result.NamedImageEntries, item)
			if !isImageMIME(mime) {
				result.ImageNamedNonImageCount++
			}
		}
	}
	if len(result.ReadFailures) > 0 {
		result.Status = "zip-entry-read-errors"
		result.Detail = "at least one exact ZIP member could not be fully read or CRC-checked; failure cause is recorded per member and is not automatically called corruption"
	} else {
		result.Detail = "ZIP central directory opened and every non-directory member was fully read through its CRC; MIME types and local archive order are recorded, not mapped to upstream order"
	}
	return result
}

func isImageMIME(mime string) bool { return strings.HasPrefix(mime, "image/") }

func looksLikeImageName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".avif", ".tif", ".tiff":
		return true
	default:
		return false
	}
}

func assessSourceAvailability(value json.RawMessage) fieldAssessment {
	status := jsonFieldString(value, "status")
	level := "unverified"
	switch {
	case strings.Contains(status, "all ") && strings.Contains(status, "byte-identical"):
		level = "source-page-payloads-verified"
	case strings.Contains(status, "payloads available") && strings.Contains(status, "byte-identical"):
		level = "source-page-payloads-verified"
	case strings.Contains(status, "metadata available") || strings.Contains(status, "page-list available") || strings.Contains(status, "chapter metadata available"):
		level = "metadata-or-partial-availability"
	case strings.Contains(status, "available") && !strings.Contains(status, "unverified"):
		level = "metadata-or-partial-availability"
	case strings.Contains(status, "no-current-exact-bookmark"):
		level = "no-exact-current-bookmark-evidence"
	}
	basis := jsonFieldString(value, "note")
	if basis == "" {
		basis = status
	}
	if basis == "" {
		basis = "no source-availability evidence value is recorded"
	}
	return fieldAssessment{Level: level, Value: cloneRaw(value), Basis: basis, EvidenceRef: []string{"register row sourceAvailability"}}
}

func assessRetrievalPermission(value json.RawMessage) fieldAssessment {
	status := jsonFieldString(value, "status")
	level := "unverified"
	switch {
	case strings.Contains(status, "user-authorized") || strings.Contains(status, "page-only"):
		level = "page-preview-only"
	case status == "full-chapter-retrieval-authorized":
		level = "full-chapter-retrieval-verified"
	}
	basis := jsonFieldString(value, "note")
	if basis == "" {
		basis = jsonFieldString(value, "nextTrigger")
	}
	if basis == "" {
		basis = status
	}
	if basis == "" {
		basis = "no retrieval-permission evidence value is recorded"
	}
	return fieldAssessment{Level: level, Value: cloneRaw(value), Basis: basis, EvidenceRef: []string{"register row retrievalPermission"}}
}

func assessOrderedPageMapping(value json.RawMessage) fieldAssessment {
	status := jsonFieldString(value, "status")
	level := "unverified"
	switch {
	case strings.Contains(status, "exact-original-sequence-match") || strings.Contains(status, "all ") && strings.Contains(status, "byte-identical"):
		level = "exact-ordered-pages-verified"
	case strings.Contains(status, "byte-identical") && strings.Contains(status, "all"):
		level = "exact-ordered-pages-verified"
	case strings.Contains(status, "indices") || strings.Contains(status, "page-list") || strings.Contains(status, "metadata"):
		level = "metadata-only-order"
	case strings.Contains(status, "sample") || strings.Contains(status, "partial"):
		level = "partial-page-evidence"
	}
	basis := status
	if basis == "" {
		basis = "no ordered-page evidence value is recorded"
	}
	return fieldAssessment{Level: level, Value: cloneRaw(value), Basis: basis, EvidenceRef: []string{"register row orderedPageEvidence"}}
}

func assessErrorClass(inventoryError, formatEvidence json.RawMessage, local localEvidence) fieldAssessment {
	classification := jsonFieldString(formatEvidence, "classification")
	symptom := jsonFieldString(formatEvidence, "inventorySymptom")
	level := "classification-recorded"
	switch classification {
	case "", "not classified beyond the original inventory symptom":
		level = "inventory-symptom-only"
	case "container result recorded; decoder/page-content status still requires separate evidence":
		level = "container-only"
	}
	if local.Status == "zip-integrity-passed" || local.Status == "zip-entry-read-errors" || local.Status == "zero-byte-file" || local.Status == "rar-signature-present" {
		level = "local-format-evidence-added"
	}
	basis := strings.TrimSpace(strings.Join([]string{symptom, classification, local.Detail}, "; "))
	if basis == "" {
		basis = "no error-class evidence is recorded"
	}
	value, _ := json.Marshal(map[string]json.RawMessage{"inventoryError": cloneRaw(inventoryError), "formatDecoderEvidence": cloneRaw(formatEvidence)})
	return fieldAssessment{Level: level, Value: value, Basis: basis, EvidenceRef: []string{"register row inventoryError and formatDecoderEvidence", "this report localArchiveEvidence"}}
}

func jsonFieldString(value json.RawMessage, key string) string {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(value, &object); err != nil {
		return ""
	}
	var result string
	_ = json.Unmarshal(object[key], &result)
	return result
}

func cloneRaw(value json.RawMessage) json.RawMessage {
	if len(value) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), value...)
}

func evidenceRefs(registerPath string, rowIndex int, fieldName string, value json.RawMessage) []string {
	refs := []string{fmt.Sprintf("%s#/rows/%d/%s", registerPath, rowIndex, fieldName)}
	var walk func(any, string)
	walk = func(value any, key string) {
		switch typed := value.(type) {
		case map[string]any:
			for childKey, child := range typed {
				walk(child, childKey)
			}
		case []any:
			for _, child := range typed {
				walk(child, key)
			}
		case string:
			if key == "path" || key == "report" || key == "sourceFile" || key == "evidenceFile" || key == "endpoint" || key == "url" {
				if strings.HasPrefix(typed, "/") || strings.HasPrefix(typed, "https://") || strings.HasPrefix(typed, "http://") {
					refs = append(refs, typed)
				}
			}
		}
	}
	var parsed any
	if json.Unmarshal(value, &parsed) == nil {
		walk(parsed, "")
	}
	seen := make(map[string]struct{}, len(refs))
	unique := make([]string, 0, len(refs))
	for _, ref := range refs {
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		unique = append(unique, ref)
	}
	if len(unique) > 1 {
		sort.Strings(unique[1:])
	}
	return unique
}

func writeReport(path string, result report) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
