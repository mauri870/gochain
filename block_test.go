package gochain

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// The expected hash was computed outside of Go from the encoding documented on
// ComputeHash. A change here means existing chains are no longer valid.
func TestGenesisHash(t *testing.T) {
	const want = "38e240507ccdc658a41f28ce861e54fcd7b5d7d5799dfcb29d8887732b758a5db0da538c10b5086aad6e679658fc18b2"

	if got := Genesis(DefaultParams).Hash; got != want {
		t.Errorf("genesis hash = %s, want %s", got, want)
	}
}

func TestComputeHashCoversEveryField(t *testing.T) {
	newBlock := func() Block {
		return Block{
			Index: 1, Timestamp: 2, Difficulty: 3, PreviousHash: "previous", Nonce: 4,
			Transactions: []Transaction{{From: "from", To: "to", Amount: 5, Nonce: 6, Data: json.RawMessage(`7`), PublicKey: []byte("key"), Signature: []byte("signature")}},
		}
	}

	original, err := newBlock().ComputeHash()
	if err != nil {
		t.Fatal(err)
	}

	for name, change := range map[string]func(*Block){
		"index":        func(b *Block) { b.Index++ },
		"timestamp":    func(b *Block) { b.Timestamp++ },
		"difficulty":   func(b *Block) { b.Difficulty++ },
		"previousHash": func(b *Block) { b.PreviousHash = "other" },
		"nonce":        func(b *Block) { b.Nonce++ },
		"from":         func(b *Block) { b.Transactions[0].From = "other" },
		"to":           func(b *Block) { b.Transactions[0].To = "other" },
		"amount":       func(b *Block) { b.Transactions[0].Amount++ },
		"sequence":     func(b *Block) { b.Transactions[0].Nonce++ },
		"data":         func(b *Block) { b.Transactions[0].Data = json.RawMessage(`8`) },
		"publicKey":    func(b *Block) { b.Transactions[0].PublicKey = []byte("other") },
		"signature":    func(b *Block) { b.Transactions[0].Signature = []byte("other") },
		"added":        func(b *Block) { b.Transactions = append(b.Transactions, b.Transactions[0]) },
		"removed":      func(b *Block) { b.Transactions = nil },
	} {
		block := newBlock()
		change(&block)

		hash, err := block.ComputeHash()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if hash == original {
			t.Errorf("changing %s did not change the hash", name)
		}
	}
}

func TestLeadingZeroBits(t *testing.T) {
	for _, test := range []struct {
		hash []byte
		want int
	}{
		{[]byte{0x80, 0}, 0},
		{[]byte{0x01, 0}, 7},
		{[]byte{0, 0x40}, 9},
		{[]byte{0, 0}, 16},
	} {
		if got := leadingZeroBits(test.hash); got != test.want {
			t.Errorf("leadingZeroBits(%x) = %d, want %d", test.hash, got, test.want)
		}
	}
}

func TestMineStops(t *testing.T) {
	block := Block{Difficulty: maxDifficulty}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := mine(ctx, &block, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want %v", err, context.Canceled)
	}

	stop := make(chan struct{})
	close(stop)
	if err := mine(context.Background(), &block, stop); !errors.Is(err, errStaleTip) {
		t.Errorf("error = %v, want %v", err, errStaleTip)
	}
}
