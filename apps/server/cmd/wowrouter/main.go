package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"airoute/server/app"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8787", "local address to listen on")
	allowRemote := flag.Bool("allow-remote", false, "allow a non-loopback -addr (requires a panel password and a router API key)")
	dataDir := flag.String("data", "", "directory for the SQLite database and secret key")
	webDir := flag.String("web", "", "built panel directory")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, app.Options{
		Addr:        *addr,
		DataDir:     *dataDir,
		WebDir:      *webDir,
		AllowRemote: *allowRemote,
	}); err != nil {
		log.Fatal(err)
	}
}
