package main

import (
	"flag"
	"log"
	"log/slog"
	"os"

	"lark/apps/conversation/di"
	"lark/apps/conversation/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/conversation.yaml", "config file")
	flag.Parse()
	if os.Getenv("SWALLOW_CONVERSATION_DEBUG") == "1" {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug})))
	}
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
