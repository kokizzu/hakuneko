package main

import (
	"context"
	"encoding/json"
	"log"
	"os"

	"github.com/kokizzu/hakuneko-modern/conf"
	"github.com/kokizzu/hakuneko-modern/model"
)

func main() {
	cfg, err := conf.Load()
	if err != nil {
		log.Fatal(err)
	}
	store, err := model.Open(cfg.DatabasePath)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	summary, err := store.Summary(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(summary); err != nil {
		log.Fatal(err)
	}
}
