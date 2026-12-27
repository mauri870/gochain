package gochain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
)

func checkBalance(t *testing.T, chain *BlockChain, w wallet, want uint64) {
	t.Helper()

	balance, _, err := chain.Account(w.address)
	if err != nil {
		t.Fatal(err)
	}

	if balance != want {
		t.Errorf("balance = %d, want %d", balance, want)
	}
}

// checkRoundTrip encodes the chain as a peer would receive it and validates
// the decoded copy
func checkRoundTrip(t *testing.T, chain *BlockChain) {
	t.Helper()

	encoded, err := json.Marshal(chain.Blocks())
	if err != nil {
		t.Fatal(err)
	}

	var decoded []Block
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}

	if err := Validate(testParams, decoded); err != nil {
		t.Errorf("decoded chain is not valid: %v", err)
	}
}

func TestPayment(t *testing.T) {
	chain := NewBlockChain(testParams)

	if err := chain.AddTransaction(alice.pay(t, bob, 1, 0)); !errors.Is(err, ErrInsufficientFunds) {
		t.Errorf("error = %v, want %v", err, ErrInsufficientFunds)
	}

	mineBlock(t, chain, alice)
	payment := alice.pay(t, bob, 30, 0)
	if err := chain.AddTransaction(payment); err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct {
		transaction Transaction
		want        error
	}{
		"twice":        {payment, ErrKnownTransaction},
		"double spend": {alice.pay(t, carol, 30, 1), ErrInsufficientFunds},
		"same nonce":   {alice.pay(t, carol, 1, 0), ErrInvalidNonce},
		"nonce gap":    {alice.pay(t, carol, 1, 2), ErrInvalidNonce},
		// bob cannot spend what is not mined yet
		"unconfirmed": {bob.pay(t, carol, 1, 0), ErrInsufficientFunds},
		"coinbase":    {Transaction{To: bob.address, Amount: BlockReward}, ErrInvalidAddress},
	} {
		if err := chain.AddTransaction(test.transaction); !errors.Is(err, test.want) {
			t.Errorf("%s: error = %v, want %v", name, err, test.want)
		}
	}

	mineBlock(t, chain, carol)

	checkBalance(t, chain, alice, 20)
	checkBalance(t, chain, bob, 30)
	checkBalance(t, chain, carol, 50)

	if got := len(chain.Pending()); got != 0 {
		t.Errorf("pending = %d, want 0", got)
	}

	if err := chain.AddTransaction(payment); !errors.Is(err, ErrInvalidNonce) {
		t.Errorf("replay: error = %v, want %v", err, ErrInvalidNonce)
	}
}

func TestAdd(t *testing.T) {
	miner, follower := NewBlockChain(testParams), NewBlockChain(testParams)

	first := mineBlock(t, miner, alice)
	second := mineBlock(t, miner, alice)

	if err := follower.Add(second); !errors.Is(err, ErrNotExtending) {
		t.Errorf("error = %v, want %v", err, ErrNotExtending)
	}

	if err := follower.Add(first); err != nil {
		t.Fatal(err)
	}

	if err := follower.Add(first); !errors.Is(err, ErrKnownBlock) {
		t.Errorf("error = %v, want %v", err, ErrKnownBlock)
	}

	second.Nonce++
	if err := follower.Add(second); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("error = %v, want %v", err, ErrInvalidHash)
	}
}

func TestReplaceReturnsOrphanedTransactions(t *testing.T) {
	chain, other := NewBlockChain(testParams), NewBlockChain(testParams)

	shared := mineBlock(t, chain, alice)
	if err := other.Add(shared); err != nil {
		t.Fatal(err)
	}

	// chain mines a payment and queues another
	if err := chain.AddTransaction(alice.pay(t, bob, 10, 0)); err != nil {
		t.Fatal(err)
	}
	mineBlock(t, chain, alice)
	if err := chain.AddTransaction(alice.pay(t, bob, 5, 1)); err != nil {
		t.Fatal(err)
	}

	// other mines more blocks without them
	mineBlock(t, other, carol)
	mineBlock(t, other, carol)

	if err := chain.Replace(other.Blocks()); err != nil {
		t.Fatal(err)
	}

	checkBalance(t, chain, bob, 0)
	if got := len(chain.Pending()); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}

	mineBlock(t, chain, carol)
	checkBalance(t, chain, alice, 35)
	checkBalance(t, chain, bob, 15)
}

func TestConflictingTransactionIsDropped(t *testing.T) {
	chain, other := NewBlockChain(testParams), NewBlockChain(testParams)

	if err := other.Add(mineBlock(t, chain, alice)); err != nil {
		t.Fatal(err)
	}

	// alice spends the same coins on both sides
	if err := chain.AddTransaction(alice.pay(t, bob, 50, 0)); err != nil {
		t.Fatal(err)
	}
	if err := other.AddTransaction(alice.pay(t, carol, 50, 0)); err != nil {
		t.Fatal(err)
	}

	if err := chain.Add(mineBlock(t, other, carol)); err != nil {
		t.Fatal(err)
	}

	if got := len(chain.Pending()); got != 0 {
		t.Errorf("pending = %d, want 0", got)
	}
	checkBalance(t, chain, bob, 0)
}

func TestRoundTrip(t *testing.T) {
	chain := NewBlockChain(testParams)
	mineBlock(t, chain, alice)

	for i, data := range []string{
		`null`,
		`"<script>&\u2028"`,
		"\"\u2028\u2029\"",
		`"\/ \u0041"`,
		`1.00e+2`,
		`12345678901234567890123456789`,
		"{\n\t\"nested\": [true, {}]\n}",
		`{"duplicate": 1, "duplicate": 2}`,
		"\"invalid UTF-8 \xff\"",
		strings.Repeat("[", MaxDataSize/2) + strings.Repeat("]", MaxDataSize/2),
	} {
		transaction := Transaction{To: bob.address, Nonce: uint64(i), Data: json.RawMessage(data)}
		if err := transaction.Sign(alice.key); err != nil {
			t.Fatal(err)
		}
		if err := chain.AddTransaction(transaction); err != nil {
			t.Fatal(err)
		}
	}
	mineBlock(t, chain, alice)

	checkRoundTrip(t, chain)
}

func TestInvalidData(t *testing.T) {
	for name, data := range map[string]string{
		"empty":      "",
		"not JSON":   "{",
		"two values": "1 2",
		"too large":  `"` + strings.Repeat("a", MaxDataSize) + `"`,
	} {
		transaction := Transaction{To: bob.address, Data: json.RawMessage(data)}
		if err := transaction.Sign(alice.key); !errors.Is(err, ErrInvalidData) {
			t.Errorf("%s: error = %v, want %v", name, err, ErrInvalidData)
		}
	}
}

func TestReturnedValuesAreCopies(t *testing.T) {
	chain := NewBlockChain(testParams)
	mineBlock(t, chain, alice)

	payment := alice.pay(t, bob, 1, 0)
	if err := chain.AddTransaction(payment); err != nil {
		t.Fatal(err)
	}
	payment.Data[0] = 'X'
	chain.Pending()[0].Data[0] = 'X'

	mined := mineBlock(t, chain, alice)
	mined.Transactions[1].Data[0] = 'X'
	chain.Latest().Transactions[1].Data[0] = 'X'
	chain.Blocks()[2].Transactions[1].Data[0] = 'X'

	checkRoundTrip(t, chain)
}

func TestConcurrentUse(t *testing.T) {
	const miners = 20
	chain := NewBlockChain(testParams)

	var wg sync.WaitGroup
	for range miners {
		wg.Go(func() {
			if _, err := chain.Mine(context.Background(), alice.address); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			chain.Latest()
			if err := Validate(testParams, chain.Blocks()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	checkBalance(t, chain, alice, miners*BlockReward)
}

func FuzzTransactionData(f *testing.F) {
	for _, seed := range []string{`null`, `"<>&"`, ` { "a" : [1.5e3] } `, `"\ud800"`, `{`} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		chain := NewBlockChain(testParams)
		mineBlock(t, chain, alice)

		transaction := Transaction{To: bob.address, Data: data}
		if err := transaction.Sign(alice.key); err != nil {
			if !errors.Is(err, ErrInvalidData) {
				t.Fatalf("error = %v, want %v", err, ErrInvalidData)
			}
			return
		}

		if err := chain.AddTransaction(transaction); err != nil {
			t.Fatal(err)
		}
		mineBlock(t, chain, alice)

		checkRoundTrip(t, chain)
	})
}
