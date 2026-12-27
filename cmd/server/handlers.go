package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/mauri870/gochain"
)

// maxBodySize is the largest request body the server reads. A block full of
// signed transactions takes about 1.5 MB.
const maxBodySize = 2 << 20

func (n *node) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/blocks", n.handleGetBlocks)
	mux.HandleFunc("POST /api/blocks", n.handlePostBlock)
	mux.HandleFunc("GET /api/transactions", n.handleGetTransactions)
	mux.HandleFunc("POST /api/transactions", n.handlePostTransaction)
	mux.HandleFunc("GET /api/accounts/{address}", n.handleGetAccount)
	mux.HandleFunc("GET /api/peers", n.handleGetPeers)
	mux.HandleFunc("POST /api/add-peer", n.handlePostAddPeer)
	mux.HandleFunc("POST /api/mine-block", n.handlePostMineBlock)

	return mux
}

func (n *node) handleGetBlocks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]gochain.Block{"blocks": n.chain.Blocks()})
}

// handlePostBlock receives a block announced by a peer
func (n *node) handlePostBlock(w http.ResponseWriter, r *http.Request) {
	var block gochain.Block
	if !readJSON(w, r, &block) {
		return
	}

	err := n.chain.Add(block)
	switch {
	case err == nil:
		log.Printf("Received block %d: %s", block.Index, block.Hash)
		n.announceBlock(block)
		writeJSON(w, http.StatusOK, "")
	case errors.Is(err, gochain.ErrKnownBlock):
		writeJSON(w, http.StatusOK, "")
	case errors.Is(err, gochain.ErrNotExtending):
		// the sender may be on a chain with more work than ours
		n.requestSync()
		writeJSON(w, http.StatusAccepted, "")
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func (n *node) handleGetTransactions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]gochain.Transaction{"transactions": n.chain.Pending()})
}

func (n *node) handlePostTransaction(w http.ResponseWriter, r *http.Request) {
	var transaction gochain.Transaction
	if !readJSON(w, r, &transaction) {
		return
	}

	err := n.chain.AddTransaction(transaction)
	switch {
	case errors.Is(err, gochain.ErrKnownTransaction):
		// not broadcast again, or it would loop between the peers
	case errors.Is(err, gochain.ErrPoolFull):
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	default:
		n.broadcast("/api/transactions", transaction)
	}

	id, err := transaction.ID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (n *node) handleGetAccount(w http.ResponseWriter, r *http.Request) {
	balance, nonce, err := n.chain.Account(r.PathValue("address"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]uint64{"balance": balance, "nonce": nonce})
}

func (n *node) handleGetPeers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]string{"peers": n.peerList()})
}

func (n *node) handlePostAddPeer(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Peer string `json:"peer"`
	}

	if !readJSON(w, r, &request) {
		return
	}

	if err := n.addPeer(request.Peer); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, "")
}

func (n *node) handlePostMineBlock(w http.ResponseWriter, r *http.Request) {
	request := struct {
		Miner string `json:"miner"`
	}{Miner: n.miner}

	if !readJSON(w, r, &request) {
		return
	}

	// mining can take longer than the write timeout of the server
	err := http.NewResponseController(w).SetWriteDeadline(time.Time{})
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	block, err := n.mine(r.Context(), request.Miner)
	switch {
	case errors.Is(err, gochain.ErrInvalidAddress):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		writeJSON(w, http.StatusOK, block)
	}
}

// readJSON decodes the request body into v, leaving v untouched if the body is
// empty. On failure it writes the error response and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodySize))
	if err != nil {
		status := http.StatusBadRequest
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, err.Error())
		return false
	}

	if len(body) == 0 {
		return true
	}

	if err := json.Unmarshal(body, v); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}

	return true
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("Writing response: %v", err)
	}
}
