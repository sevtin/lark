package main

import (
	"flag"
	"log"

	"lark/apps/msg/di"
	"lark/apps/msg/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/msg.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
