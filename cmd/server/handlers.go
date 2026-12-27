package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/mauri870/gochain"
)

// maxBodySize is the largest request body the server reads
const maxBodySize = 1 << 20

type blockChainHandler struct {
	chain *gochain.BlockChain

	mu    sync.Mutex // mu guards peers
	peers []string
}

func newHandler(chain *gochain.BlockChain) http.Handler {
	h := &blockChainHandler{chain: chain, peers: []string{}}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/blocks", h.handleGetBlocks)
	mux.HandleFunc("GET /api/peers", h.handleGetPeers)
	mux.HandleFunc("POST /api/mine-block", h.handlePostMineBlock)
	mux.HandleFunc("POST /api/add-peer", h.handlePostAddPeer)

	return mux
}

func (h *blockChainHandler) handleGetBlocks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]gochain.Block{"blocks": h.chain.Blocks()})
}

func (h *blockChainHandler) handleGetPeers(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	peers := slices.Clone(h.peers)
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string][]string{"peers": peers})
}

func (h *blockChainHandler) handlePostMineBlock(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Data json.RawMessage `json:"data"`
	}

	if !readJSON(w, r, &request) {
		return
	}

	// an explicit null is valid data, a missing field is not
	if request.Data == nil {
		writeError(w, http.StatusBadRequest, "missing data")
		return
	}

	// mining can take longer than the write timeout of the server
	err := http.NewResponseController(w).SetWriteDeadline(time.Time{})
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	block, err := h.chain.Mine(r.Context(), request.Data)
	if errors.Is(err, gochain.ErrInvalidData) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	log.Printf("Created block %s", block.Hash)
	writeJSON(w, http.StatusOK, block)
}

func (h *blockChainHandler) handlePostAddPeer(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Peer string `json:"peer"`
	}

	if !readJSON(w, r, &request) {
		return
	}

	if request.Peer == "" {
		writeError(w, http.StatusBadRequest, "empty peer")
		return
	}

	h.mu.Lock()
	h.peers = append(h.peers, request.Peer)
	h.mu.Unlock()

	log.Printf("Added peer: %q", request.Peer)
	writeJSON(w, http.StatusOK, "")
}

// readJSON decodes the request body into v. On failure it writes the error
// response and returns false.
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
