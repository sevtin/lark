package main

import (
	"flag"
	"log"

	"lark/apps/friend/di"
	"lark/apps/friend/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/friend.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
