package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mauri870/gochain"
)

func newTestHandler() (http.Handler, *gochain.BlockChain) {
	chain := gochain.NewBlockChain(gochain.NewBlock())
	return newHandler(chain), chain
}

func request(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()

	var v T
	if err := json.NewDecoder(rec.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}

	return v
}

func TestGetBlocks(t *testing.T) {
	handler, _ := newTestHandler()

	rec := request(handler, http.MethodGet, "/api/blocks", "")
	blocks := decode[struct{ Blocks []gochain.Block }](t, rec).Blocks

	if len(blocks) != 1 {
		t.Errorf("chain length = %d, want 1", len(blocks))
	}
}

func TestPostMineBlock(t *testing.T) {
	handler, chain := newTestHandler()

	rec := request(handler, http.MethodPost, "/api/mine-block", `{"data": "Hello World!"}`)
	block := decode[gochain.Block](t, rec)

	if chain.GetLatestBlock().Data != block.Data {
		t.Error("The block data must be the same as the latest block inserted")
	}
}

func TestPeers(t *testing.T) {
	handler, _ := newTestHandler()

	rec := request(handler, http.MethodPost, "/api/add-peer", `{"peer": "ws://localhost:1000"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	rec = request(handler, http.MethodGet, "/api/peers", "")
	got := decode[struct{ Peers []string }](t, rec).Peers

	if want := []string{"ws://localhost:1000"}; !slices.Equal(got, want) {
		t.Errorf("peers = %v, want %v", got, want)
	}
}
