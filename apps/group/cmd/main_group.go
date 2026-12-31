package main

import (
	"flag"
	"log"

	"lark/apps/group/di"
	"lark/apps/group/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/group.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
