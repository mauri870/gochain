package gochain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The expected hash was computed outside of Go from the encoding documented on
// ComputeHash. A change here means existing chains are no longer valid.
func TestGenesisHash(t *testing.T) {
	const want = "aa38f7808edb9469402dfdc46d7062324cd156f0f81ed11d2f1de1ca94fafddb"

	if got := Genesis(DefaultParams).Hash; got != want {
		t.Errorf("genesis hash = %s, want %s", got, want)
	}
}

func TestComputeHashCoversEveryField(t *testing.T) {
	block := Block{Index: 1, Timestamp: 2, Difficulty: 3, Data: json.RawMessage(`"data"`), PreviousHash: "previous", Nonce: 4}
	original, err := block.ComputeHash()
	if err != nil {
		t.Fatal(err)
	}

	for name, change := range map[string]func(*Block){
		"index":        func(b *Block) { b.Index++ },
		"timestamp":    func(b *Block) { b.Timestamp++ },
		"data":         func(b *Block) { b.Data = json.RawMessage(`"other"`) },
		"previousHash": func(b *Block) { b.PreviousHash = "other" },
		"difficulty":   func(b *Block) { b.Difficulty++ },
		"nonce":        func(b *Block) { b.Nonce++ },
	} {
		changed := block
		change(&changed)

		hash, err := changed.ComputeHash()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if hash == original {
			t.Errorf("changing %s did not change the hash", name)
		}
	}
}

func TestComputeHashInvalidData(t *testing.T) {
	deep := strings.Repeat("[", 9999) + strings.Repeat("]", 9999)

	for name, data := range map[string]string{
		"empty":      "",
		"not JSON":   "{",
		"two values": "1 2",
		"too deep":   deep,
	} {
		_, err := Block{Data: json.RawMessage(data)}.ComputeHash()
		if !errors.Is(err, ErrInvalidData) {
			t.Errorf("%s: error = %v, want %v", name, err, ErrInvalidData)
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
