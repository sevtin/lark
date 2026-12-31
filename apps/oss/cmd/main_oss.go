package main

import (
	"flag"
	"log"

	"lark/apps/oss/di"
	"lark/apps/oss/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/oss.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
