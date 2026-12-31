package main

import (
	"flag"
	"lark/apps/wallet/di"
	"lark/apps/wallet/internal/config"
	"log"
)

func main() {
	path := flag.String("cfg", "configs/wallet.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
