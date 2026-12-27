package gochain

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

var testParams = Params{Difficulty: 4}

// remine gives a modified block a valid proof of work, as an attacker would
func remine(t *testing.T, block *Block) {
	t.Helper()

	if err := mine(context.Background(), block, nil); err != nil {
		t.Fatal(err)
	}
}

func newTestChain(t *testing.T, data ...string) *BlockChain {
	t.Helper()

	chain := NewBlockChain(testParams)
	for _, d := range data {
		if _, err := chain.Mine(context.Background(), json.RawMessage(d)); err != nil {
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

	if err := Validate(testParams, decoded); err != nil {
		t.Errorf("decoded chain is not valid: %v", err)
	}
}

func TestValidate(t *testing.T) {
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
			remine(t, &b[1])
			return b
		}, ErrInvalidPreviousHash},
		{"easier difficulty", func(t *testing.T, b []Block) []Block {
			b[2].Difficulty--
			remine(t, &b[2])
			return b
		}, ErrInvalidDifficulty},
	} {
		t.Run(test.name, func(t *testing.T) {
			blocks := newTestChain(t, `"first"`, `"second"`).Blocks()

			if err := Validate(testParams, test.tamper(t, blocks)); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestConcurrentUse(t *testing.T) {
	const writers = 20
	chain := NewBlockChain(testParams)

	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			if _, err := chain.Mine(context.Background(), json.RawMessage(`1`)); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := Validate(testParams, chain.Blocks()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	if got := len(chain.Blocks()); got != writers+1 {
		t.Errorf("chain length = %d, want %d", got, writers+1)
	}
}

func TestInsufficientWork(t *testing.T) {
	block := newTestChain(t, `1`).Latest()

	for {
		block.Nonce++
		hash, err := block.ComputeHash()
		if err != nil {
			t.Fatal(err)
		}
		block.Hash = hash

		if hash[0] != '0' {
			break
		}
	}

	if err := Validate(testParams, []Block{Genesis(testParams), block}); !errors.Is(err, ErrInsufficientWork) {
		t.Errorf("error = %v, want %v", err, ErrInsufficientWork)
	}
}

func TestAdd(t *testing.T) {
	blocks := newTestChain(t, `1`, `2`).Blocks()
	follower := NewBlockChain(testParams)

	if err := follower.Add(blocks[2]); !errors.Is(err, ErrNotExtending) {
		t.Errorf("error = %v, want %v", err, ErrNotExtending)
	}

	if err := follower.Add(blocks[1]); err != nil {
		t.Fatal(err)
	}

	if err := follower.Add(blocks[1]); !errors.Is(err, ErrKnownBlock) {
		t.Errorf("error = %v, want %v", err, ErrKnownBlock)
	}

	blocks[2].Nonce++
	if err := follower.Add(blocks[2]); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("error = %v, want %v", err, ErrInvalidHash)
	}
}
