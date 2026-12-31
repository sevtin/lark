package main

import (
	"flag"
	"log"

	"lark/apps/user/di"
	"lark/apps/user/internal/config"
)

func main() {
	path := flag.String("cfg", "configs/user.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	di.NewApp(cfg).Run()
}
