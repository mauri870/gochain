package main

import (
	"bytes"
	"crypto/mldsa"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mauri870/gochain"
)

var testParams = gochain.Params{Difficulty: 4}

func newKey(name byte) (*mldsa.PrivateKey, string) {
	key, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), []byte(strings.Repeat(string(name), mldsa.PrivateKeySize)))
	if err != nil {
		panic(err)
	}

	return key, gochain.Address(key.PublicKey())
}

var (
	aliceKey, alice = newKey('a')
	_, bob          = newKey('b')
)

func newTestNode(t *testing.T) *node {
	n := newNode(gochain.NewBlockChain(testParams), "", "", time.Hour)
	t.Cleanup(n.close)
	return n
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
	handler := newTestNode(t).handler()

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

func TestConfirmedPaymentIsLogged(t *testing.T) {
	n := newTestNode(t)
	if _, err := n.mine(t.Context(), alice); err != nil {
		t.Fatal(err)
	}

	transaction := payment(t, 7, 0)
	if err := n.chain.AddTransaction(transaction); err != nil {
		t.Fatal(err)
	}
	id, err := transaction.ID()
	if err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })

	if _, err := n.mine(t.Context(), alice); err != nil {
		t.Fatal(err)
	}

	want := fmt.Sprintf("Confirmed in block 2: 7 coin from %.12s to %.12s, transaction %.12s", alice, bob, id)
	if got := output.String(); !strings.Contains(got, want) {
		t.Errorf("log = %q, want it to contain %q", got, want)
	}
}

// A peer must be able to announce the largest block that can be mined
func TestFullBlock(t *testing.T) {
	miner, follower := newTestNode(t), newTestNode(t)

	first, err := miner.chain.Mine(t.Context(), alice)
	if err != nil {
		t.Fatal(err)
	}
	if err := follower.chain.Add(first); err != nil {
		t.Fatal(err)
	}

	data := json.RawMessage(`"` + strings.Repeat("a", gochain.MaxDataSize-2) + `"`)
	for nonce := range uint64(gochain.MaxTransactions - 1) {
		transaction := gochain.Transaction{To: bob, Nonce: nonce, Data: data}
		if err := transaction.Sign(aliceKey); err != nil {
			t.Fatal(err)
		}
		if err := miner.chain.AddTransaction(transaction); err != nil {
			t.Fatal(err)
		}
	}

	full, err := miner.chain.Mine(t.Context(), alice)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(full.Transactions); got != gochain.MaxTransactions {
		t.Fatalf("transactions = %d, want %d", got, gochain.MaxTransactions)
	}

	expect[any](t, follower.handler(), http.MethodPost, "/api/blocks", encode(t, full))
}

func TestDefaultMiner(t *testing.T) {
	n := newNode(gochain.NewBlockChain(testParams), "", alice, time.Hour)
	t.Cleanup(n.close)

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
		{"bad block", http.MethodPost, "/api/blocks", `{"index":1}`, http.StatusBadRequest},
		{"bad account", http.MethodGet, "/api/accounts/me", "", http.StatusBadRequest},
		{"empty peer", http.MethodPost, "/api/add-peer", `{"peer":""}`, http.StatusBadRequest},
		{"wrong method", http.MethodGet, "/api/mine-block", "", http.StatusMethodNotAllowed},
	} {
		t.Run(test.name, func(t *testing.T) {
			n := newTestNode(t)

			if rec := request(n.handler(), test.method, test.path, test.body); rec.Code != test.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, test.want, rec.Body)
			}

			if got := len(n.chain.Blocks()); got != 1 {
				t.Errorf("chain length = %d, want 1", got)
			}
		})
	}
}
