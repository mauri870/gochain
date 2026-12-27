package gochain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The expected hash was computed outside of Go from the encoding documented on
// ComputeHash. A change here means existing chains are no longer valid.
func TestGenesisHash(t *testing.T) {
	const want = "31b71ec164ae2182058dda371031bfb9be9fa0c8fc4383b9aad067ac1e7024d2"

	if got := Genesis().Hash; got != want {
		t.Errorf("genesis hash = %s, want %s", got, want)
	}
}

func TestComputeHashCoversEveryField(t *testing.T) {
	block := Block{Index: 1, Timestamp: 2, Data: json.RawMessage(`"data"`), PreviousHash: "previous"}
	original, err := block.ComputeHash()
	if err != nil {
		t.Fatal(err)
	}

	for name, change := range map[string]func(*Block){
		"index":        func(b *Block) { b.Index++ },
		"timestamp":    func(b *Block) { b.Timestamp++ },
		"data":         func(b *Block) { b.Data = json.RawMessage(`"other"`) },
		"previousHash": func(b *Block) { b.PreviousHash = "other" },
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
