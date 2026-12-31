package main

import (
	"flag"
	"log"

	"lark/apps/history/di"
	"lark/apps/history/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/history.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
