package backuppath

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckRejectsHomeAndSymlinkedHomeDestinations(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(home, ".local", "state", "library.sqlite")
	if err := Check(home, inside); err == nil {
		t.Fatalf("Check(%q, %q) succeeded; want home-directory refusal", home, inside)
	}

	alias := filepath.Join(root, "home-link")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	throughAlias := filepath.Join(alias, "backups", "library.sqlite")
	if err := Check(home, throughAlias); err == nil {
		t.Fatalf("Check(%q, %q) succeeded; want symlink-resolved home refusal", home, throughAlias)
	}
}

func TestCheckAllowsMountedPathOutsideHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(root, "media", "library.sqlite")
	if err := Check(home, external); err != nil {
		t.Fatalf("Check(%q, %q) = %v; want external destination accepted", home, external, err)
	}
}
