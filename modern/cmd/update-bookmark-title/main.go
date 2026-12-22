package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kokizzu/hakuneko-modern/model"
)

type correctionReport struct {
	Connector     string    `json:"connector"`
	MangaID       string    `json:"mangaId"`
	ExpectedTitle string    `json:"expectedTitle"`
	CurrentTitle  string    `json:"currentTitle"`
	NewTitle      string    `json:"newTitle"`
	Applied       bool      `json:"applied"`
	Tags          []string  `json:"tags"`
	ImportedAt    time.Time `json:"importedAt"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("update-bookmark-title", flag.ContinueOnError)
	databasePath := flags.String("database", filepath.Join(userHome(), ".local", "share", "hakuneko-go", "library.sqlite"), "HakuNeko SQLite database")
	connector := flags.String("connector", "", "exact bookmark connector ID")
	mangaID := flags.String("manga-id", "", "exact bookmark ID")
	expectedTitle := flags.String("expected-title", "", "current title required for the guarded update")
	newTitle := flags.String("title", "", "correct title to store")
	apply := flags.Bool("apply", false, "apply the title-only correction; default is a read-only plan")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	*connector = strings.ToLower(strings.TrimSpace(*connector))
	*mangaID = strings.TrimSpace(*mangaID)
	*expectedTitle = strings.TrimSpace(*expectedTitle)
	*newTitle = strings.TrimSpace(*newTitle)
	if *connector == "" || *mangaID == "" || *expectedTitle == "" || *newTitle == "" {
		return errors.New("--connector, --manga-id, --expected-title, and --title are required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := model.Open(*databasePath)
	if err != nil {
		return fmt.Errorf("open library database: %w", err)
	}
	defer store.Close()
	bookmark, err := store.GetBookmark(ctx, *connector, *mangaID)
	if err != nil {
		return fmt.Errorf("read exact bookmark: %w", err)
	}
	if bookmark.Title != *expectedTitle {
		return fmt.Errorf("bookmark title changed: expected %q, found %q", *expectedTitle, bookmark.Title)
	}
	report := correctionReport{
		Connector: bookmark.Connector, MangaID: bookmark.MangaID,
		ExpectedTitle: *expectedTitle, CurrentTitle: bookmark.Title,
		NewTitle: *newTitle, Tags: bookmark.Tags, ImportedAt: bookmark.ImportedAt,
	}
	if *apply {
		if err := store.UpdateBookmarkTitleIfExpected(ctx, *connector, *mangaID, *expectedTitle, *newTitle); err != nil {
			return fmt.Errorf("apply guarded title correction: %w", err)
		}
		updated, err := store.GetBookmark(ctx, *connector, *mangaID)
		if err != nil {
			return fmt.Errorf("verify corrected bookmark: %w", err)
		}
		if updated.Title != *newTitle {
			return fmt.Errorf("title verification failed: got %q, want %q", updated.Title, *newTitle)
		}
		report.CurrentTitle = updated.Title
		report.Tags = updated.Tags
		report.Applied = true
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

func userHome() string {
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return "."
}
