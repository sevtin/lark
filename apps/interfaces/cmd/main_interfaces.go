package main

import (
	"flag"
	"log"

	"lark/apps/interfaces/di"
	"lark/apps/interfaces/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/interfaces.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
