package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mauri870/gochain"
)

const syncInterval = 10 * time.Second

func main() {
	address := flag.String("address", "localhost:3000", "The address to listen on")
	publicURL := flag.String("url", "", "The URL peers reach this node at (default: derived from -address)")
	miner := flag.String("miner", "", "The account address that receives mining rewards")
	mine := flag.Bool("mine", false, "Mine blocks continuously, requires -miner")
	peers := flag.String("peers", "", "Comma separated URLs of peers to connect to at startup")
	flag.Parse()

	self, err := selfURL(*publicURL, *address)
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	chain := gochain.NewBlockChain(gochain.DefaultParams)
	if *miner != "" {
		if _, _, err := chain.Account(*miner); err != nil {
			log.Fatal(err)
		}
	} else if *mine {
		log.Fatal("-mine requires -miner")
	}

	n := newNode(chain, self, *miner, syncInterval)
	defer n.close()

	if err := n.addPeers(*peers); err != nil {
		log.Print(err)
		return
	}

	if *mine {
		n.background(func() {
			for {
				if _, err := n.mine(n.ctx, *miner); err != nil {
					if n.ctx.Err() == nil {
						log.Printf("Mining stopped: %v", err)
					}
					return
				}
			}
		})
	}

	server := &http.Server{
		Addr:         *address,
		Handler:      n.handler(),
		BaseContext:  func(net.Listener) context.Context { return ctx },
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  time.Minute,
	}

	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(timeout); err != nil {
			log.Printf("Shutting down: %v", err)
		}
	}()

	log.Printf("Listening on %s", *address)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
	}
}

// selfURL returns the URL peers should use, or nothing if it cannot be known
func selfURL(publicURL, address string) (string, error) {
	if publicURL != "" {
		return parsePeer(publicURL)
	}

	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return "", err
	}

	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		return "", nil
	}

	return parsePeer("http://" + address)
}
