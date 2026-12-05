package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/domain"
	"github.com/kokizzu/hakuneko-modern/model"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: reset-connector-rate-limit <connector> [connector ...]")
		os.Exit(2)
	}

	connectors := domain.NewConnectors()
	selected := make(map[string]struct{}, len(os.Args)-1)
	for _, connector := range os.Args[1:] {
		connector = strings.TrimSpace(connector)
		if _, supported := connectors[connector]; !supported {
			fmt.Fprintf(os.Stderr, "unknown connector %q\n", connector)
			os.Exit(2)
		}
		selected[connector] = struct{}{}
	}

	cfg, err := conf.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load HakuNeko config: %v\n", err)
		os.Exit(1)
	}
	store, err := model.Open(cfg.DatabasePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open HakuNeko library: %v\n", err)
		os.Exit(1)
	}
	defer store.Close()

	for connector := range selected {
		cleared, err := store.ResetConnectorScanState(context.Background(), connector)
		if err != nil {
			fmt.Fprintf(os.Stderr, "reset %s rate-limit state: %v\n", connector, err)
			os.Exit(1)
		}
		fmt.Printf("%s: cleared %d per-title scan checks and connector cooldown\n", connector, cleared)
	}
}
