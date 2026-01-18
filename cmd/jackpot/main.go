package main

import (
	"flag"
	"log"

	"jackpot/internal/client"
)

func main() {
	serverAddr := flag.String("server", client.DefaultServerAddr, "server wss address")
	ascii := flag.Bool("ascii", false, "use ASCII symbols")
	flag.Parse()

	app, err := client.NewApp(*serverAddr, *ascii)
	if err != nil {
		log.Fatalf("init: %v", err)
	}
	if err := app.Run(); err != nil {
		log.Fatalf("run: %v", err)
	}
}
