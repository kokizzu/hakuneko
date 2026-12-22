package backuppath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CheckUserHome rejects a backup destination that resolves inside the current
// user's home directory. It also checks existing symlinked parent directories.
func CheckUserHome(destination string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve user home directory: %w", err)
	}
	return Check(home, destination)
}

// Check rejects destinations that are lexically or physically inside home.
func Check(home, destination string) error {
	if strings.TrimSpace(home) == "" || strings.TrimSpace(destination) == "" {
		return errors.New("home and backup destination are required")
	}
	homePath, err := filepath.Abs(filepath.Clean(home))
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	destinationPath, err := filepath.Abs(filepath.Clean(destination))
	if err != nil {
		return fmt.Errorf("resolve backup destination: %w", err)
	}
	if isWithin(homePath, destinationPath) {
		return errors.New("backup destination must be outside the home directory")
	}
	resolvedHome, err := resolvePath(homePath)
	if err != nil {
		return fmt.Errorf("resolve home directory symlinks: %w", err)
	}
	resolvedDestination, err := resolvePath(destinationPath)
	if err != nil {
		return fmt.Errorf("resolve backup destination symlinks: %w", err)
	}
	if isWithin(resolvedHome, resolvedDestination) {
		return errors.New("backup destination resolves inside the home directory")
	}
	return nil
}

func isWithin(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative))
}

func resolvePath(path string) (string, error) {
	current := path
	missing := make([]string, 0)
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for index := len(missing) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, missing[index])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}
