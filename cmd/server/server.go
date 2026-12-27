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
	miner := flag.String("miner", "", "The account address that receives mining rewards")
	flag.Parse()

	chain := gochain.NewBlockChain(gochain.DefaultParams)
	if *miner != "" {
		if _, _, err := chain.Account(*miner); err != nil {
			log.Fatal(err)
		}
	}

	server := &http.Server{
		Addr:         *address,
		Handler:      newNode(chain, *miner).handler(),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  time.Minute,
	}

	log.Printf("Listening on %s", *address)
	log.Fatal(server.ListenAndServe())
}
