package main

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mauri870/gochain"
)

var testParams = gochain.Params{Difficulty: 4}

func newKey(name byte) (ed25519.PrivateKey, string) {
	key := ed25519.NewKeyFromSeed([]byte(strings.Repeat(string(name), ed25519.SeedSize)))
	return key, gochain.Address(key.Public().(ed25519.PublicKey))
}

var (
	aliceKey, alice = newKey('a')
	_, bob          = newKey('b')
)

func newTestNode() *node {
	return newNode(gochain.NewBlockChain(testParams), "")
}

func request(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func expect[T any](t *testing.T, handler http.Handler, method, path, body string) T {
	t.Helper()

	rec := request(handler, method, path, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s: status = %d: %s", method, path, rec.Code, rec.Body)
	}

	var v T
	if err := json.NewDecoder(rec.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}

	return v
}

func payment(t *testing.T, amount, nonce uint64) gochain.Transaction {
	t.Helper()

	transaction := gochain.Transaction{To: bob, Amount: amount, Nonce: nonce, Data: json.RawMessage(`"<hi>"`)}
	if err := transaction.Sign(aliceKey); err != nil {
		t.Fatal(err)
	}

	return transaction
}

func encode(t *testing.T, v any) string {
	t.Helper()

	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return string(encoded)
}

type account struct{ Balance, Nonce uint64 }

func TestPaymentThroughAPI(t *testing.T) {
	handler := newTestNode().handler()

	expect[gochain.Block](t, handler, http.MethodPost, "/api/mine-block", `{"miner":"`+alice+`"}`)
	expect[any](t, handler, http.MethodPost, "/api/transactions", encode(t, payment(t, 20, 0)))
	// sending it again is not an error
	expect[any](t, handler, http.MethodPost, "/api/transactions", encode(t, payment(t, 20, 0)))

	pending := expect[struct{ Transactions []gochain.Transaction }](t, handler, http.MethodGet, "/api/transactions", "")
	if len(pending.Transactions) != 1 {
		t.Fatalf("pending = %d, want 1", len(pending.Transactions))
	}

	expect[gochain.Block](t, handler, http.MethodPost, "/api/mine-block", `{"miner":"`+alice+`"}`)

	got := expect[account](t, handler, http.MethodGet, "/api/accounts/"+bob, "")
	if want := (account{Balance: 20}); got != want {
		t.Errorf("bob = %+v, want %+v", got, want)
	}

	blocks := expect[struct{ Blocks []gochain.Block }](t, handler, http.MethodGet, "/api/blocks", "").Blocks
	if err := gochain.Validate(testParams, blocks); err != nil {
		t.Error(err)
	}
}

func TestDefaultMiner(t *testing.T) {
	n := newNode(gochain.NewBlockChain(testParams), alice)

	block := expect[gochain.Block](t, n.handler(), http.MethodPost, "/api/mine-block", "")
	if got := block.Transactions[0].To; got != alice {
		t.Errorf("miner = %s, want %s", got, alice)
	}
}

func TestBadRequests(t *testing.T) {
	large := `{"data":"` + strings.Repeat("a", maxBodySize) + `"}`

	for _, test := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"no miner", http.MethodPost, "/api/mine-block", "", http.StatusBadRequest},
		{"bad miner", http.MethodPost, "/api/mine-block", `{"miner":"me"}`, http.StatusBadRequest},
		{"malformed", http.MethodPost, "/api/transactions", `{"to":`, http.StatusBadRequest},
		{"trailing content", http.MethodPost, "/api/transactions", `{} 2`, http.StatusBadRequest},
		{"unsigned", http.MethodPost, "/api/transactions", `{"to":"` + bob + `"}`, http.StatusBadRequest},
		{"large body", http.MethodPost, "/api/transactions", large, http.StatusRequestEntityTooLarge},
		{"no funds", http.MethodPost, "/api/transactions", encode(t, payment(t, 1, 0)), http.StatusBadRequest},
		{"bad account", http.MethodGet, "/api/accounts/me", "", http.StatusBadRequest},
		{"empty peer", http.MethodPost, "/api/add-peer", `{"peer":""}`, http.StatusBadRequest},
		{"wrong method", http.MethodGet, "/api/mine-block", "", http.StatusMethodNotAllowed},
	} {
		t.Run(test.name, func(t *testing.T) {
			n := newTestNode()

			if rec := request(n.handler(), test.method, test.path, test.body); rec.Code != test.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, test.want, rec.Body)
			}

			if got := len(n.chain.Blocks()); got != 1 {
				t.Errorf("chain length = %d, want 1", got)
			}
		})
	}
}

func TestPeers(t *testing.T) {
	handler := newTestNode().handler()

	expect[any](t, handler, http.MethodPost, "/api/add-peer", `{"peer": "http://localhost:1000"}`)
	got := expect[struct{ Peers []string }](t, handler, http.MethodGet, "/api/peers", "").Peers

	if want := []string{"http://localhost:1000"}; !slices.Equal(got, want) {
		t.Errorf("peers = %v, want %v", got, want)
	}
}
