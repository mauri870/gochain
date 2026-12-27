package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mauri870/gochain"
)

const (
	maxPeers = 32
	// maxSyncSize is the largest response read from a peer. A longer chain
	// cannot be synchronized.
	maxSyncSize = 256 << 20
)

var errInvalidPeer = errors.New("invalid peer")

// node keeps a chain in agreement with the chains of its peers
type node struct {
	chain  *gochain.BlockChain
	self   string // self is the URL that peers can reach this node at, if known
	miner  string // miner receives the rewards when a request names no one
	client *http.Client

	ctx          context.Context // ctx is done when the node is closed
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	syncRequests chan struct{}

	mu    sync.Mutex // mu guards peers and closed
	peers []string
}

func newNode(chain *gochain.BlockChain, self, miner string, syncInterval time.Duration) *node {
	ctx, cancel := context.WithCancel(context.Background())
	n := &node{
		chain: chain,
		self:  self,
		miner: miner,
		client: &http.Client{
			Timeout: 10 * time.Second,
			// a peer must not send us to another address
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		ctx:          ctx,
		cancel:       cancel,
		syncRequests: make(chan struct{}, 1),
		peers:        []string{},
	}

	n.background(func() { n.syncLoop(syncInterval) })

	return n
}

// close stops all communication with peers
func (n *node) close() {
	n.mu.Lock()
	n.cancel()
	n.mu.Unlock()

	n.wg.Wait()
}

// background runs f unless the node is closed
func (n *node) background(f func()) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.ctx.Err() == nil {
		n.wg.Go(f)
	}
}

func (n *node) peerList() []string {
	n.mu.Lock()
	defer n.mu.Unlock()

	return slices.Clone(n.peers)
}

// parsePeer returns the canonical form of the URL of a peer
func parsePeer(address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errInvalidPeer, err)
	}

	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: %q is not of the form http://host:port", errInvalidPeer, address)
	}

	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// addPeer registers a peer, asks it to register this node too and
// synchronizes with it. Adding a known peer does nothing.
func (n *node) addPeer(address string) error {
	peer, err := parsePeer(address)
	if err != nil {
		return err
	}

	if peer == n.self {
		return fmt.Errorf("%w: %q is this node", errInvalidPeer, address)
	}

	n.mu.Lock()
	known := slices.Contains(n.peers, peer)
	full := len(n.peers) >= maxPeers
	if !known && !full {
		n.peers = append(n.peers, peer)
	}
	n.mu.Unlock()

	if known {
		return nil
	}
	if full {
		return fmt.Errorf("%w: already have %d peers", errInvalidPeer, maxPeers)
	}

	log.Printf("Added peer: %q", peer)
	if n.self != "" {
		n.background(func() { n.post(peer+"/api/add-peer", map[string]string{"peer": n.self}) })
	}
	n.requestSync()

	return nil
}

// addPeers adds each URL of a comma separated list
func (n *node) addPeers(list string) error {
	for address := range strings.SplitSeq(list, ",") {
		if address == "" {
			continue
		}
		if err := n.addPeer(address); err != nil {
			return err
		}
	}

	return nil
}

// broadcast sends v to every peer without waiting for them
func (n *node) broadcast(path string, v any) {
	for _, peer := range n.peerList() {
		n.background(func() { n.post(peer+path, v) })
	}
}

func (n *node) announceBlock(block gochain.Block) {
	n.broadcast("/api/blocks", block)
}

// mine creates a block and announces it to the peers
func (n *node) mine(ctx context.Context, miner string) (gochain.Block, error) {
	block, err := n.chain.Mine(ctx, miner)
	if err != nil {
		return gochain.Block{}, err
	}

	log.Printf("Mined block %d: %s", block.Index, block.Hash)
	logConfirmed(block)
	n.announceBlock(block)

	return block, nil
}

// logConfirmed reports the payments of a block. Only the node that mines the
// block does it, so that a network logs each one once. They are pending again
// if the block is later abandoned.
func logConfirmed(block gochain.Block) {
	// the first transaction is the reward of the miner
	for _, t := range block.Transactions[1:] {
		id, err := t.ID()
		if err != nil {
			log.Printf("Identifying a transaction: %v", err)
			continue
		}

		log.Printf("Confirmed in block %d: %d coin from %.12s to %.12s, transaction %.12s", block.Index, t.Amount, t.From, t.To, id)
	}
}

func (n *node) requestSync() {
	select {
	case n.syncRequests <- struct{}{}:
	default: // a synchronization is already waiting to run
	}
}

// syncLoop synchronizes on request, and periodically to recover from lost
// messages
func (n *node) syncLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-n.ctx.Done():
			return
		case <-ticker.C:
		case <-n.syncRequests:
		}

		for _, peer := range n.peerList() {
			n.syncChain(peer)
			n.syncPending(peer)
		}
	}
}

// syncChain adopts the chain of a peer if it has more work
func (n *node) syncChain(peer string) {
	var response struct {
		Blocks []gochain.Block `json:"blocks"`
	}

	if err := n.get(peer+"/api/blocks", &response); err != nil {
		log.Printf("Synchronizing with %q: %v", peer, err)
		return
	}

	err := n.chain.Replace(response.Blocks)
	if errors.Is(err, gochain.ErrLessWork) {
		return
	}
	if err != nil {
		log.Printf("Rejected the chain of %q: %v", peer, err)
		return
	}

	latest := n.chain.Latest()
	log.Printf("Switched to the chain of %q at block %d", peer, latest.Index)
	n.announceBlock(latest)
}

// syncPending queues the pending transactions of a peer
func (n *node) syncPending(peer string) {
	var response struct {
		Transactions []gochain.Transaction `json:"transactions"`
	}

	if err := n.get(peer+"/api/transactions", &response); err != nil {
		log.Printf("Synchronizing with %q: %v", peer, err)
		return
	}

	for _, transaction := range response.Transactions {
		// most are already pending, and the rest may not apply to our chain
		_ = n.chain.AddTransaction(transaction)
	}
}

func (n *node) get(address string, v any) error {
	req, err := http.NewRequestWithContext(n.ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}

	res, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", res.Status)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxSyncSize+1))
	if err != nil {
		return err
	}
	if len(body) > maxSyncSize {
		return fmt.Errorf("response larger than %d bytes", maxSyncSize)
	}

	return json.Unmarshal(body, v)
}

// post sends a message to a peer. Failures are only logged, as the periodic
// synchronization makes up for them.
func (n *node) post(address string, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		log.Printf("Encoding message: %v", err)
		return
	}

	req, err := http.NewRequestWithContext(n.ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		log.Printf("Sending to %q: %v", address, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")

	res, err := n.client.Do(req)
	if err != nil {
		log.Printf("Sending to %q: %v", address, err)
		return
	}
	res.Body.Close()
}
