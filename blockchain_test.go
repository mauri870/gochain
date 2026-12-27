package gochain

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

func newTestChain(t *testing.T, data ...string) *BlockChain {
	t.Helper()

	chain := NewBlockChain()
	for _, d := range data {
		if _, err := chain.Append(json.RawMessage(d)); err != nil {
			t.Fatal(err)
		}
	}

	return chain
}

func TestRoundTrip(t *testing.T) {
	chain := newTestChain(t, `null`, `"<script>&\u2028"`, `{ "b": 1.00e+2, "a": "\/" }`)

	encoded, err := json.Marshal(chain.Blocks())
	if err != nil {
		t.Fatal(err)
	}

	var decoded []Block
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}

	if err := Validate(decoded); err != nil {
		t.Errorf("decoded chain is not valid: %v", err)
	}
}

func TestValidate(t *testing.T) {
	// rehash makes a tampered block consistent with itself, as an attacker would
	rehash := func(t *testing.T, block *Block) {
		t.Helper()

		hash, err := block.ComputeHash()
		if err != nil {
			t.Fatal(err)
		}
		block.Hash = hash
	}

	for _, test := range []struct {
		name   string
		tamper func(*testing.T, []Block) []Block
		want   error
	}{
		{"untouched", func(_ *testing.T, b []Block) []Block { return b }, nil},
		{"empty", func(_ *testing.T, _ []Block) []Block { return nil }, ErrEmptyChain},
		{"missing genesis", func(_ *testing.T, b []Block) []Block { return b[1:] }, ErrInvalidGenesis},
		{"removed block", func(_ *testing.T, b []Block) []Block { return append(b[:1], b[2:]...) }, ErrInvalidIndex},
		{"changed data", func(_ *testing.T, b []Block) []Block {
			b[1].Data = json.RawMessage(`"forged"`)
			return b
		}, ErrInvalidHash},
		{"rehashed block", func(t *testing.T, b []Block) []Block {
			b[1].Data = json.RawMessage(`"forged"`)
			rehash(t, &b[1])
			return b
		}, ErrInvalidPreviousHash},
	} {
		t.Run(test.name, func(t *testing.T) {
			blocks := newTestChain(t, `"first"`, `"second"`).Blocks()

			if err := Validate(test.tamper(t, blocks)); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestConcurrentUse(t *testing.T) {
	const writers = 20
	chain := NewBlockChain()

	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			if _, err := chain.Append(json.RawMessage(`1`)); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := Validate(chain.Blocks()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	if got := len(chain.Blocks()); got != writers+1 {
		t.Errorf("chain length = %d, want %d", got, writers+1)
	}
}
