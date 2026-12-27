package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/mauri870/gochain"
)

func main() {
	address := flag.String("address", ":3000", "The address to listen on")
	flag.Parse()

	server := &http.Server{
		Addr:         *address,
		Handler:      newHandler(gochain.NewBlockChain(gochain.DefaultParams)),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  time.Minute,
	}

	log.Printf("Listening on %s", *address)
	log.Fatal(server.ListenAndServe())
}
