package main

import (
	"flag"
	"log"

	"lark/apps/msg_store/di"
	"lark/apps/msg_store/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/msg_store.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
