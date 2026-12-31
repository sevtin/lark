package main

import (
	"flag"
	"log"

	"lark/apps/gateway/di"
	"lark/apps/gateway/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/gateway.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
