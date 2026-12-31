package main

import (
	"flag"
	"log"

	"lark/apps/scheduler/di"
	"lark/apps/scheduler/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/scheduler.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}

	di.NewApp(cfg).Run()
}
