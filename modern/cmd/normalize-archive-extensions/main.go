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
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const planVersion = 1

type plan struct {
	Version   int       `json:"version"`
	Root      string    `json:"root"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Items     []item    `json:"items"`
}

type item struct {
	Source    string `json:"source"`
	Target    string `json:"target"`
	SizeBytes int64  `json:"sizeBytes"`
	ModTimeNS int64  `json:"modTimeNs"`
	SHA256    string `json:"sha256,omitempty"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
}

type summary struct {
	Mode    string         `json:"mode"`
	Root    string         `json:"root"`
	Plan    string         `json:"plan"`
	Items   int            `json:"items"`
	States  map[string]int `json:"states"`
	Elapsed int64          `json:"elapsedMs"`
}

func main() {
	mode := flag.String("mode", "", "plan, verify, apply, rollback, or report")
	root := flag.String("root", "", "legacy manga root containing _mixed and MixSource")
	manifest := flag.String("plan", "", "durable JSON plan path")
	flag.Parse()

	started := time.Now()
	result, err := run(*mode, *root, *manifest, testArchive)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	result.Elapsed = time.Since(started).Milliseconds()
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(mode, root, manifest string, verifyArchive func(string) error) (summary, error) {
	if strings.TrimSpace(manifest) == "" {
		return summary{}, errors.New("plan path is required")
	}
	manifest, err := filepath.Abs(manifest)
	if err != nil {
		return summary{}, fmt.Errorf("resolve plan path: %w", err)
	}
	if mode == "plan" {
		if strings.TrimSpace(root) == "" {
			return summary{}, errors.New("root is required for plan mode")
		}
		root, err = filepath.Abs(root)
		if err != nil {
			return summary{}, fmt.Errorf("resolve archive root: %w", err)
		}
		if pathWithin(root, manifest) {
			return summary{}, errors.New("plan must be stored outside the archive root")
		}
		if _, err := os.Lstat(manifest); err == nil {
			return summary{}, fmt.Errorf("refusing to overwrite existing plan %q", manifest)
		} else if !errors.Is(err, os.ErrNotExist) {
			return summary{}, fmt.Errorf("inspect plan path: %w", err)
		}
		p, err := buildPlan(root)
		if err != nil {
			return summary{}, err
		}
		if err := writePlan(manifest, p); err != nil {
			return summary{}, err
		}
		return summarize(mode, manifest, p), nil
	}

	p, err := readPlan(manifest)
	if err != nil {
		return summary{}, err
	}
	if strings.TrimSpace(root) != "" {
		root, err = filepath.Abs(root)
		if err != nil {
			return summary{}, fmt.Errorf("resolve archive root: %w", err)
		}
		if root != p.Root {
			return summary{}, fmt.Errorf("plan root %q does not match requested root %q", p.Root, root)
		}
	}

	switch mode {
	case "verify":
		for i := range p.Items {
			retryToolCrash := p.Items[i].State == "invalid" && strings.Contains(p.Items[i].Reason, "7z test returned signal")
			if p.Items[i].State != "planned" && !retryToolCrash {
				continue
			}
			if err := verifyItem(p.Root, &p.Items[i], verifyArchive); err != nil {
				p.Items[i].State = "invalid"
				p.Items[i].Reason = err.Error()
			} else {
				p.Items[i].State = "verified"
				p.Items[i].Reason = "archive integrity passed; source hash pinned"
			}
			p.UpdatedAt = time.Now().UTC()
			if err := writePlan(manifest, p); err != nil {
				return summary{}, err
			}
		}
	case "apply":
		for i := range p.Items {
			if p.Items[i].State != "verified" {
				continue
			}
			if err := applyItem(p.Root, &p.Items[i]); err != nil {
				p.Items[i].State = "apply-blocked"
				p.Items[i].Reason = err.Error()
			} else {
				p.Items[i].State = "renamed"
				p.Items[i].Reason = "renamed and hash verified"
			}
			p.UpdatedAt = time.Now().UTC()
			if err := writePlan(manifest, p); err != nil {
				return summary{}, err
			}
		}
	case "rollback":
		for i := range p.Items {
			if p.Items[i].State != "renamed" {
				continue
			}
			if err := rollbackItem(p.Root, &p.Items[i]); err != nil {
				p.Items[i].State = "rollback-blocked"
				p.Items[i].Reason = err.Error()
			} else {
				p.Items[i].State = "rolled-back"
				p.Items[i].Reason = "original extension restored and hash verified"
			}
			p.UpdatedAt = time.Now().UTC()
			if err := writePlan(manifest, p); err != nil {
				return summary{}, err
			}
		}
	case "report":
	case "plan":
		return summary{}, errors.New("plan mode must create a new plan")
	default:
		return summary{}, fmt.Errorf("unsupported mode %q", mode)
	}
	return summarize(mode, manifest, p), nil
}

func buildPlan(root string) (plan, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return plan{}, fmt.Errorf("inspect archive root: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return plan{}, errors.New("archive root must be a real directory")
	}

	p := plan{Version: planVersion, Root: root, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	for _, name := range []string{"_mixed", "MixSource"} {
		directory := filepath.Join(root, name)
		if _, err := os.Lstat(directory); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return plan{}, fmt.Errorf("inspect %s: %w", name, err)
		}
		err := filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.Type()&os.ModeSymlink != 0 {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(path))
			var targetExt string
			switch ext {
			case ".zip":
				targetExt = ".cbz"
			case ".rar":
				targetExt = ".cbr"
			default:
				return nil
			}
			fileInfo, err := os.Lstat(path)
			if err != nil {
				return fmt.Errorf("inspect %q: %w", path, err)
			}
			if !fileInfo.Mode().IsRegular() {
				return nil
			}
			item := item{Source: path, Target: strings.TrimSuffix(path, filepath.Ext(path)) + targetExt, SizeBytes: fileInfo.Size(), ModTimeNS: fileInfo.ModTime().UnixNano(), State: "planned"}
			if _, err := os.Lstat(item.Target); err == nil {
				item.State = "blocked"
				item.Reason = "target extension already exists"
			} else if !errors.Is(err, os.ErrNotExist) {
				item.State = "blocked"
				item.Reason = "cannot inspect target extension"
			}
			p.Items = append(p.Items, item)
			return nil
		})
		if err != nil {
			return plan{}, fmt.Errorf("scan %s: %w", name, err)
		}
	}
	sort.Slice(p.Items, func(i, j int) bool { return p.Items[i].Source < p.Items[j].Source })
	return p, nil
}

func verifyItem(root string, candidate *item, verifyArchive func(string) error) error {
	if err := validateItemPaths(root, *candidate); err != nil {
		return err
	}
	info, err := os.Lstat(candidate.Source)
	if err != nil {
		return fmt.Errorf("source unavailable: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != candidate.SizeBytes || info.ModTime().UnixNano() != candidate.ModTimeNS {
		return errors.New("source file identity changed after planning")
	}
	if _, err := os.Lstat(candidate.Target); err == nil {
		return errors.New("target extension already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect target: %w", err)
	}
	if verifyArchive == nil {
		return errors.New("archive integrity verifier is unavailable")
	}
	if err := verifyArchive(candidate.Source); err != nil {
		return fmt.Errorf("archive integrity check failed: %w", err)
	}
	infoAfter, err := os.Lstat(candidate.Source)
	if err != nil || infoAfter.Size() != candidate.SizeBytes || infoAfter.ModTime().UnixNano() != candidate.ModTimeNS {
		return errors.New("source file changed during integrity check")
	}
	hash, err := fileHash(candidate.Source)
	if err != nil {
		return fmt.Errorf("hash verified source: %w", err)
	}
	infoAfterHash, err := os.Lstat(candidate.Source)
	if err != nil || !infoAfterHash.Mode().IsRegular() || infoAfterHash.Size() != candidate.SizeBytes || infoAfterHash.ModTime().UnixNano() != candidate.ModTimeNS {
		return errors.New("source file changed while hashing after integrity check")
	}
	candidate.SHA256 = hash
	return nil
}

func applyItem(root string, candidate *item) error {
	if err := validateItemPaths(root, *candidate); err != nil {
		return err
	}
	info, err := os.Lstat(candidate.Source)
	if errors.Is(err, os.ErrNotExist) {
		if targetInfo, targetErr := os.Lstat(candidate.Target); targetErr == nil && targetInfo.Mode().IsRegular() {
			hash, hashErr := fileHash(candidate.Target)
			if hashErr == nil && hash == candidate.SHA256 && targetInfo.Size() == candidate.SizeBytes {
				return nil
			}
		}
		return errors.New("source is missing and target is not the verified renamed file")
	}
	if err != nil {
		return fmt.Errorf("inspect source: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != candidate.SizeBytes || info.ModTime().UnixNano() != candidate.ModTimeNS {
		return errors.New("source file identity changed after verification")
	}
	if _, err := os.Lstat(candidate.Target); err == nil {
		return errors.New("target extension already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect target: %w", err)
	}
	hash, err := fileHash(candidate.Source)
	if err != nil || hash != candidate.SHA256 {
		return errors.New("source hash changed after verification")
	}
	infoAfterHash, err := os.Lstat(candidate.Source)
	if err != nil || !infoAfterHash.Mode().IsRegular() || infoAfterHash.Size() != candidate.SizeBytes || infoAfterHash.ModTime().UnixNano() != candidate.ModTimeNS {
		return errors.New("source file changed while rechecking its hash")
	}
	if err := os.Rename(candidate.Source, candidate.Target); err != nil {
		return fmt.Errorf("rename archive: %w", err)
	}
	newInfo, err := os.Lstat(candidate.Target)
	newHash, hashErr := fileHash(candidate.Target)
	if err != nil || hashErr != nil || !newInfo.Mode().IsRegular() || newInfo.Size() != candidate.SizeBytes || newHash != candidate.SHA256 {
		if rollbackErr := os.Rename(candidate.Target, candidate.Source); rollbackErr != nil {
			return fmt.Errorf("renamed archive failed post-rename identity verification and path restoration failed: %w", rollbackErr)
		}
		return errors.New("renamed archive failed post-rename identity verification; original path restored")
	}
	return nil
}

func rollbackItem(root string, candidate *item) error {
	if err := validateItemPaths(root, *candidate); err != nil {
		return err
	}
	if _, err := os.Lstat(candidate.Source); err == nil {
		return errors.New("original path already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect original path: %w", err)
	}
	info, err := os.Lstat(candidate.Target)
	if err != nil {
		return fmt.Errorf("inspect renamed archive: %w", err)
	}
	hash, err := fileHash(candidate.Target)
	if err != nil || !info.Mode().IsRegular() || info.Size() != candidate.SizeBytes || hash != candidate.SHA256 {
		return errors.New("renamed archive no longer matches the verified file")
	}
	if err := os.Rename(candidate.Target, candidate.Source); err != nil {
		return fmt.Errorf("restore original extension: %w", err)
	}
	restoredInfo, err := os.Lstat(candidate.Source)
	restoredHash, hashErr := fileHash(candidate.Source)
	if err != nil || hashErr != nil || !restoredInfo.Mode().IsRegular() || restoredInfo.Size() != candidate.SizeBytes || restoredHash != candidate.SHA256 {
		if restoreErr := os.Rename(candidate.Source, candidate.Target); restoreErr != nil {
			return fmt.Errorf("rollback verification failed and renamed path restoration failed: %w", restoreErr)
		}
		return errors.New("rollback verification failed; renamed path restored")
	}
	return nil
}

func validateItemPaths(root string, candidate item) error {
	if candidate.Source == "" || candidate.Target == "" || candidate.Source == candidate.Target {
		return errors.New("invalid source or target path")
	}
	if !pathWithin(root, candidate.Source) || !pathWithin(root, candidate.Target) {
		return errors.New("archive path escapes the reviewed root")
	}
	rel, err := filepath.Rel(root, candidate.Source)
	if err != nil {
		return err
	}
	first := strings.Split(filepath.ToSlash(rel), "/")[0]
	if first != "_mixed" && first != "MixSource" {
		return errors.New("archive is outside the reviewed mixed folders")
	}
	sourceExt := strings.ToLower(filepath.Ext(candidate.Source))
	targetExt := strings.ToLower(filepath.Ext(candidate.Target))
	if !((sourceExt == ".zip" && targetExt == ".cbz") || (sourceExt == ".rar" && targetExt == ".cbr")) {
		return errors.New("unsupported archive extension mapping")
	}
	if filepath.Dir(candidate.Source) != filepath.Dir(candidate.Target) || strings.TrimSuffix(candidate.Source, filepath.Ext(candidate.Source)) != strings.TrimSuffix(candidate.Target, filepath.Ext(candidate.Target)) {
		return errors.New("source and target must differ only by archive extension")
	}
	return nil
}

func testArchive(path string) error {
	return verifyArchiveByType(path,
		func(archive string) error { return runArchiveTool("7z", "t", "-bd", "-bb0", archive) },
		func(archive string) error { return runArchiveTool("unrar", "t", "-inul", archive) },
	)
}

func verifyArchiveByType(path string, test7z, testUnrar func(string) error) error {
	if strings.ToLower(filepath.Ext(path)) == ".rar" {
		if err := testUnrar(path); err != nil {
			return fmt.Errorf("unrar test returned %s", err)
		}
		return nil
	}
	if err := test7z(path); err != nil {
		return fmt.Errorf("7z test returned %s", err)
	}
	return nil
}

func runArchiveTool(name string, args ...string) error {
	program, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("find %s: %w", name, err)
	}
	var previous syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &previous); err != nil {
		return fmt.Errorf("read core-dump limit: %w", err)
	}
	withoutCoreDumps := previous
	withoutCoreDumps.Cur = 0
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &withoutCoreDumps); err != nil {
		return fmt.Errorf("disable core dumps for %s: %w", name, err)
	}
	defer func() { _ = syscall.Setrlimit(syscall.RLIMIT_CORE, &previous) }()
	command := exec.Command(program, args...)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	return command.Run()
}

func fileHash(path string) (string, error) {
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

func readPlan(path string) (plan, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return plan{}, fmt.Errorf("read plan metadata: %w", err)
	}
	if !info.Mode().IsRegular() {
		return plan{}, errors.New("plan must be a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return plan{}, fmt.Errorf("read plan: %w", err)
	}
	var p plan
	if err := json.Unmarshal(data, &p); err != nil {
		return plan{}, fmt.Errorf("parse plan: %w", err)
	}
	if p.Version != planVersion || p.Root == "" {
		return plan{}, errors.New("unsupported or incomplete plan")
	}
	return p, nil
}

func writePlan(path string, p plan) error {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New("refusing to replace a non-regular plan file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect plan output: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create plan directory: %w", err)
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("encode plan: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".archive-extension-plan-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary plan: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("secure temporary plan: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write temporary plan: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("sync temporary plan: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close temporary plan: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("publish plan: %w", err)
	}
	return nil
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func summarize(mode, manifest string, p plan) summary {
	states := make(map[string]int)
	for _, candidate := range p.Items {
		states[candidate.State]++
	}
	return summary{Mode: mode, Root: p.Root, Plan: manifest, Items: len(p.Items), States: states}
}
