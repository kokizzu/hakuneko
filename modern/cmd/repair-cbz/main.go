package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kokizzu/hakuneko-modern/domain"
)

type repairPlan struct {
	Root     string       `json:"root,omitempty"`
	Reviewed bool         `json:"reviewed,omitempty"`
	Items    []repairItem `json:"items"`
}

type repairItem struct {
	Source          string `json:"source"`
	Target          string `json:"target"`
	ExpectedPages   int    `json:"expectedPages"`
	SourceSHA256    string `json:"sourceSha256,omitempty"`
	TargetSHA256    string `json:"targetSha256,omitempty"`
	SourceBytes     int64  `json:"sourceBytes,omitempty"`
	TargetBytes     int64  `json:"targetBytes,omitempty"`
	TargetPages     int    `json:"targetPages"`
	TargetPageError string `json:"targetPageError,omitempty"`
	Backup          string `json:"backup,omitempty"`
}

type repairReport struct {
	Root      string       `json:"root"`
	BackupDir string       `json:"backupDir,omitempty"`
	Reviewed  bool         `json:"reviewed"`
	Replaced  int          `json:"replaced,omitempty"`
	Items     []repairItem `json:"items"`
}

func main() {
	planPath := flag.String("plan", "", "JSON repair plan or reviewed plan")
	root := flag.String("root", "", "download library root")
	backupDir := flag.String("backup", "", "existing rollback directory outside the library root")
	apply := flag.Bool("apply", false, "apply a previously reviewed plan")
	flag.Parse()

	if strings.TrimSpace(*planPath) == "" || strings.TrimSpace(*root) == "" {
		fatal("--plan and --root are required")
	}
	contents, err := os.ReadFile(*planPath)
	if err != nil {
		fatal("read repair plan: %v", err)
	}
	var plan repairPlan
	if err := json.Unmarshal(contents, &plan); err != nil {
		fatal("decode repair plan: %v", err)
	}
	if *apply {
		report, err := applyReviewedPlan(*root, *backupDir, plan)
		if err != nil {
			fatal("apply repair plan: %v", err)
		}
		writeJSON(report)
		return
	}
	reviewed, err := reviewRepairPlan(*root, plan)
	if err != nil {
		fatal("review repair plan: %v", err)
	}
	writeJSON(repairReport{Root: reviewed.Root, Reviewed: true, Items: reviewed.Items})
}

func reviewRepairPlan(root string, plan repairPlan) (repairPlan, error) {
	rootPath, err := canonicalDirectory(root)
	if err != nil {
		return repairPlan{}, fmt.Errorf("resolve library root: %w", err)
	}
	if len(plan.Items) == 0 {
		return repairPlan{}, errors.New("repair plan contains no items")
	}
	if plan.Root != "" {
		planRoot, err := canonicalDirectory(plan.Root)
		if err != nil || planRoot != rootPath {
			return repairPlan{}, errors.New("reviewed plan library root does not match --root")
		}
	}

	reviewed := repairPlan{Root: rootPath, Reviewed: true, Items: make([]repairItem, 0, len(plan.Items))}
	seenTargets := make(map[string]struct{}, len(plan.Items))
	for index, item := range plan.Items {
		if strings.TrimSpace(item.Source) == "" || strings.TrimSpace(item.Target) == "" || item.ExpectedPages < 1 {
			return repairPlan{}, fmt.Errorf("item %d requires source, target, and a positive expectedPages", index+1)
		}
		sourcePath, sourceInfo, err := regularFileUnderRoot(rootPath, item.Source)
		if err != nil {
			return repairPlan{}, fmt.Errorf("item %d source: %w", index+1, err)
		}
		targetPath, targetInfo, err := regularFileUnderRoot(rootPath, item.Target)
		if err != nil {
			return repairPlan{}, fmt.Errorf("item %d target: %w", index+1, err)
		}
		if sourcePath == targetPath {
			return repairPlan{}, fmt.Errorf("item %d source and target are the same file", index+1)
		}
		if _, duplicate := seenTargets[targetPath]; duplicate {
			return repairPlan{}, fmt.Errorf("item %d repeats target %s", index+1, targetPath)
		}
		seenTargets[targetPath] = struct{}{}

		sourcePages, err := domain.CountCBZPages(sourcePath)
		if err != nil {
			return repairPlan{}, fmt.Errorf("item %d source archive: %w", index+1, err)
		}
		if sourcePages != item.ExpectedPages {
			return repairPlan{}, fmt.Errorf("item %d source has %d pages, expected %d", index+1, sourcePages, item.ExpectedPages)
		}
		targetPages, targetPageErr := domain.CountCBZPages(targetPath)
		if targetPageErr == nil && targetPages > 0 {
			return repairPlan{}, fmt.Errorf("item %d target already contains %d image pages", index+1, targetPages)
		}

		sourceHash, err := fileSHA256(sourcePath)
		if err != nil {
			return repairPlan{}, fmt.Errorf("item %d hash source: %w", index+1, err)
		}
		targetHash, err := fileSHA256(targetPath)
		if err != nil {
			return repairPlan{}, fmt.Errorf("item %d hash target: %w", index+1, err)
		}
		if plan.Reviewed {
			if item.SourceSHA256 == "" || item.TargetSHA256 == "" {
				return repairPlan{}, fmt.Errorf("item %d reviewed plan is missing source or target hash", index+1)
			}
			if sourceHash != item.SourceSHA256 || targetHash != item.TargetSHA256 {
				return repairPlan{}, fmt.Errorf("item %d source or target changed after review", index+1)
			}
			if item.TargetPages != targetPages {
				return repairPlan{}, fmt.Errorf("item %d target page count changed after review", index+1)
			}
		}
		if targetPages != 0 {
			return repairPlan{}, fmt.Errorf("item %d target has an unexpected page count %d", index+1, targetPages)
		}

		reviewed.Items = append(reviewed.Items, repairItem{
			Source: sourcePath, Target: targetPath, ExpectedPages: item.ExpectedPages,
			SourceSHA256: sourceHash, TargetSHA256: targetHash,
			SourceBytes: sourceInfo.Size(), TargetBytes: targetInfo.Size(),
			TargetPages: targetPages, TargetPageError: errorText(targetPageErr),
		})
	}
	return reviewed, nil
}

func applyReviewedPlan(root, backupDir string, plan repairPlan) (repairReport, error) {
	if !plan.Reviewed {
		return repairReport{}, errors.New("apply requires the reviewed JSON produced by repair-cbz-plan")
	}
	if strings.TrimSpace(backupDir) == "" {
		return repairReport{}, errors.New("a rollback directory is required")
	}
	reviewed, err := reviewRepairPlan(root, plan)
	if err != nil {
		return repairReport{}, err
	}
	backupAbs, err := filepath.Abs(backupDir)
	if err != nil {
		return repairReport{}, fmt.Errorf("resolve rollback directory: %w", err)
	}
	if pathIsWithin(reviewed.Root, backupAbs) {
		return repairReport{}, errors.New("rollback directory must be outside the download library")
	}
	if err := os.MkdirAll(backupAbs, 0o700); err != nil {
		return repairReport{}, fmt.Errorf("create rollback directory: %w", err)
	}
	backupPath, err := canonicalDirectory(backupAbs)
	if err != nil {
		return repairReport{}, fmt.Errorf("resolve rollback directory: %w", err)
	}
	if pathIsWithin(reviewed.Root, backupPath) {
		return repairReport{}, errors.New("rollback directory must be outside the download library")
	}

	report := repairReport{Root: reviewed.Root, BackupDir: backupPath, Reviewed: true, Items: make([]repairItem, 0, len(reviewed.Items))}
	for index, item := range reviewed.Items {
		backupName := hex.EncodeToString(sha256Bytes([]byte(item.Target))) + ".original"
		item.Backup = filepath.Join(backupPath, backupName)
		if err := copyFileExclusive(item.Target, item.Backup, 0o600); err != nil {
			return report, fmt.Errorf("item %d create rollback copy: %w", index+1, err)
		}
		backupHash, err := fileSHA256(item.Backup)
		if err != nil || backupHash != item.TargetSHA256 {
			return report, fmt.Errorf("item %d rollback copy did not match original target", index+1)
		}

		tempPath, err := copyToTemp(item.Source, filepath.Dir(item.Target), fileMode(item.Target))
		if err != nil {
			return report, fmt.Errorf("item %d stage replacement: %w", index+1, err)
		}
		stagedPages, err := domain.CountCBZPages(tempPath)
		if err != nil || stagedPages != item.ExpectedPages {
			_ = os.Remove(tempPath)
			return report, fmt.Errorf("item %d staged replacement failed page-count verification", index+1)
		}
		stagedHash, err := fileSHA256(tempPath)
		if err != nil || stagedHash != item.SourceSHA256 {
			_ = os.Remove(tempPath)
			return report, fmt.Errorf("item %d staged replacement hash does not match source", index+1)
		}
		if err := os.Rename(tempPath, item.Target); err != nil {
			_ = os.Remove(tempPath)
			return report, fmt.Errorf("item %d atomically replace target: %w", index+1, err)
		}
		finalPages, pageErr := domain.CountCBZPages(item.Target)
		finalHash, hashErr := fileSHA256(item.Target)
		if pageErr != nil || finalPages != item.ExpectedPages || hashErr != nil || finalHash != item.SourceSHA256 {
			if restoreErr := restoreBackup(item.Backup, item.Target, fileMode(item.Target)); restoreErr != nil {
				return report, fmt.Errorf("item %d verification failed and rollback failed: %w", index+1, restoreErr)
			}
			return report, fmt.Errorf("item %d replacement failed final verification and was rolled back", index+1)
		}
		report.Replaced++
		report.Items = append(report.Items, item)
	}
	return report, nil
}

func regularFileUnderRoot(root, path string) (string, os.FileInfo, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errors.New("path is not a regular, non-symlink file")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", nil, err
	}
	if !pathIsWithin(root, resolved) {
		return "", nil, errors.New("path resolves outside the download library root")
	}
	return resolved, info, nil
}

func canonicalDirectory(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", resolved)
	}
	return resolved, nil
}

func pathIsWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative))
}

func copyFileExclusive(source, destination string, mode os.FileMode) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(destination)
		return errors.Join(copyErr, syncErr, closeErr)
	}
	return nil
}

func copyToTemp(source, directory string, mode os.FileMode) (string, error) {
	input, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer input.Close()
	output, err := os.CreateTemp(directory, ".hakuneko-repair-*.tmp")
	if err != nil {
		return "", err
	}
	path := output.Name()
	_, copyErr := io.Copy(output, input)
	chmodErr := output.Chmod(mode.Perm())
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil || chmodErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(path)
		return "", errors.Join(copyErr, chmodErr, syncErr, closeErr)
	}
	return path, nil
}

func restoreBackup(backup, target string, mode os.FileMode) error {
	tempPath, err := copyToTemp(backup, filepath.Dir(target), mode)
	if err != nil {
		return err
	}
	if err := os.Rename(tempPath, target); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	return nil
}

func fileMode(path string) os.FileMode {
	info, err := os.Stat(path)
	if err != nil {
		return 0o600
	}
	return info.Mode()
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func sha256Bytes(data []byte) []byte {
	hash := sha256.Sum256(data)
	return hash[:]
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func writeJSON(value any) {
	if err := json.NewEncoder(os.Stdout).Encode(value); err != nil {
		fatal("write report: %v", err)
	}
}
