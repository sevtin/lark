package main

import (
	"flag"
	"lark/apps/red/di"
	"lark/apps/red/internal/config"
	"log"
)

func main() {
	path := flag.String("cfg", "configs/red.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
