package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mauri870/gochain"
)

// partition is a network in which some hosts cannot reach each other
type partition struct {
	mu       sync.Mutex
	isolated string // isolated is the host cut off from the others
}

func (p *partition) isolate(host string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.isolated = host
}

// transport returns the connection of the node at host to the network
func (p *partition) transport(host string) http.RoundTripper {
	return roundTripper(func(r *http.Request) (*http.Response, error) {
		p.mu.Lock()
		cut := p.isolated != "" && (host == p.isolated) != (r.URL.Host == p.isolated)
		p.mu.Unlock()

		if cut {
			return nil, errors.New("unreachable")
		}

		return http.DefaultTransport.RoundTrip(r)
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func startNode(t *testing.T, network *partition, syncInterval time.Duration) *node {
	t.Helper()

	server := httptest.NewUnstartedServer(nil)
	host := server.Listener.Addr().String()

	n := newNode(gochain.NewBlockChain(testParams), "http://"+host, "", syncInterval)
	n.client.Transport = network.transport(host)

	server.Config.Handler = n.handler()
	server.Start()

	t.Cleanup(func() {
		n.close()
		server.Close()
	})

	return n
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func converged(tip string, nodes ...*node) func() bool {
	return func() bool {
		return !slices.ContainsFunc(nodes, func(n *node) bool { return n.chain.Latest().Hash != tip })
	}
}

func mustAddPeer(t *testing.T, n, peer *node) {
	t.Helper()

	if err := n.addPeer(peer.self); err != nil {
		t.Fatal(err)
	}
}

func mustMine(t *testing.T, n *node, miner string) gochain.Block {
	t.Helper()

	block, err := n.mine(context.Background(), miner)
	if err != nil {
		t.Fatal(err)
	}

	return block
}

// With a long synchronization interval, only the messages sent on each change
// keep the nodes in agreement
func TestBroadcast(t *testing.T) {
	network := &partition{}
	a, b, c := startNode(t, network, time.Hour), startNode(t, network, time.Hour), startNode(t, network, time.Hour)

	// a and c are only connected through b
	mustAddPeer(t, a, b)
	mustAddPeer(t, c, b)
	eventually(t, "peers to register each other", func() bool { return len(b.peerList()) == 2 })

	tip := mustMine(t, a, alice).Hash
	eventually(t, "the block to arrive", converged(tip, a, b, c))

	rec := request(a.handler(), http.MethodPost, "/api/transactions", encode(t, payment(t, 1, 0)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	eventually(t, "the transaction to arrive", func() bool { return len(c.chain.Pending()) == 1 })
}

func TestPartitionHeals(t *testing.T) {
	const interval = 50 * time.Millisecond
	network := &partition{}
	a, b, c := startNode(t, network, interval), startNode(t, network, interval), startNode(t, network, interval)
	mustAddPeer(t, a, b)
	mustAddPeer(t, b, c)
	mustAddPeer(t, c, a)

	tip := mustMine(t, a, alice).Hash
	eventually(t, "the first block to arrive", converged(tip, a, b, c))

	network.isolate(a.self[len("http://"):])

	// a confirms a payment that the others never see
	if err := a.chain.AddTransaction(payment(t, 10, 0)); err != nil {
		t.Fatal(err)
	}
	mustMine(t, a, alice)

	mustMine(t, b, bob)
	tip = mustMine(t, b, bob).Hash
	eventually(t, "the majority to agree", converged(tip, b, c))

	if a.chain.Latest().Hash == tip {
		t.Fatal("the isolated node was reached")
	}

	network.isolate("")
	eventually(t, "all nodes to agree", converged(tip, a, b, c))

	// the payment was undone and is pending again everywhere
	eventually(t, "the payment to spread", func() bool {
		return len(a.chain.Pending()) == 1 && len(b.chain.Pending()) == 1 && len(c.chain.Pending()) == 1
	})

	tip = mustMine(t, c, bob).Hash
	eventually(t, "the payment to be confirmed", converged(tip, a, b, c))

	for i, n := range []*node{a, b, c} {
		balance, _, err := n.chain.Account(alice)
		if err != nil {
			t.Fatal(err)
		}
		if want := uint64(gochain.BlockReward - 10); balance != want {
			t.Errorf("node %d: balance = %d, want %d", i, balance, want)
		}
	}
}

func TestParsePeer(t *testing.T) {
	for address, want := range map[string]string{
		"http://localhost:3000":  "http://localhost:3000",
		"http://LocalHost:3000/": "http://localhost:3000",
		"https://example.com":    "https://example.com",
		"":                       "",
		"localhost:3000":         "",
		"ws://localhost:3000":    "",
		"http://":                "",
		"http://user@host":       "",
		"http://host/path":       "",
		"http://host?query=1":    "",
		"http://host#fragment":   "",
	} {
		got, err := parsePeer(address)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("parsePeer(%q) = %q, %v, want %q", address, got, err, want)
		}
	}
}

func TestAddPeer(t *testing.T) {
	n := startNode(t, &partition{}, time.Hour)

	if err := n.addPeer(n.self); !errors.Is(err, errInvalidPeer) {
		t.Errorf("adding itself: error = %v, want %v", err, errInvalidPeer)
	}

	for range 2 {
		if err := n.addPeer("http://127.0.0.1:1"); err != nil {
			t.Fatal(err)
		}
	}

	if got := len(n.peerList()); got != 1 {
		t.Errorf("peers = %d, want 1", got)
	}
}

func TestAddPeers(t *testing.T) {
	n := startNode(t, &partition{}, time.Hour)

	if err := n.addPeers(""); err != nil || len(n.peerList()) != 0 {
		t.Errorf("empty list: error = %v, peers = %v", err, n.peerList())
	}

	if err := n.addPeers(",http://127.0.0.1:1,http://127.0.0.1:2"); err != nil {
		t.Fatal(err)
	}

	if want := []string{"http://127.0.0.1:1", "http://127.0.0.1:2"}; !slices.Equal(n.peerList(), want) {
		t.Errorf("peers = %v, want %v", n.peerList(), want)
	}

	if err := n.addPeers("nonsense"); !errors.Is(err, errInvalidPeer) {
		t.Errorf("error = %v, want %v", err, errInvalidPeer)
	}
}

func TestSelfURL(t *testing.T) {
	for address, want := range map[string]string{
		"localhost:3000": "http://localhost:3000",
		":3000":          "",
		"0.0.0.0:3000":   "",
		"[::]:3000":      "",
		"[::1]:3000":     "http://[::1]:3000",
	} {
		got, err := selfURL("", address)
		if err != nil || got != want {
			t.Errorf("selfURL(%q) = %q, %v, want %q", address, got, err, want)
		}
	}
}
