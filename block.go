package gochain

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrInvalidData indicates that the data of a block cannot be stored
var ErrInvalidData = errors.New("invalid block data")

// Block represents a record in a blockchain
type Block struct {
	Index        uint64          `json:"index"`        // Index is the position of the block in the chain
	Timestamp    int64           `json:"timestamp"`    // Timestamp is the unix time of the block creation
	Data         json.RawMessage `json:"data"`         // Data is the JSON value of a record
	PreviousHash string          `json:"previousHash"` // PreviousHash is the hash of the previous block
	Hash         string          `json:"hash"`         // Hash is the hash identifier for a block
}

// Genesis returns the first block of every blockchain. It is always the same,
// so that independent nodes agree on where the chain starts.
func Genesis() Block {
	genesis := Block{
		Data:         json.RawMessage(`"genesis"`),
		PreviousHash: strings.Repeat("0", 2*sha256.Size),
	}

	hash, err := genesis.ComputeHash()
	if err != nil {
		panic(err) // unreachable: the data is a constant
	}
	genesis.Hash = hash

	return genesis
}

// ComputeHash returns the SHA-256 of every field of the block except Hash.
//
// The hashed bytes are the index and the timestamp as 8 byte big-endian
// integers, followed by the previous hash and the data, each prefixed by its
// length.
func (b Block) ComputeHash() (string, error) {
	data, err := canonicalData(b.Data)
	if err != nil {
		return "", err
	}

	var payload []byte
	payload = binary.BigEndian.AppendUint64(payload, b.Index)
	payload = binary.BigEndian.AppendUint64(payload, uint64(b.Timestamp))
	payload = appendString(payload, b.PreviousHash)
	payload = appendString(payload, string(data))

	sum := sha256.Sum256(payload)

	return hex.EncodeToString(sum[:]), nil
}

// appendString appends the length of s as an 8 byte big-endian integer and then
// s. The length keeps two different lists of strings from producing the same
// bytes.
func appendString(payload []byte, s string) []byte {
	payload = binary.BigEndian.AppendUint64(payload, uint64(len(s)))
	return append(payload, s...)
}

// clone returns a copy of the block that shares no memory with it
func (b Block) clone() Block {
	b.Data = slices.Clone(b.Data)
	return b
}

// canonicalData returns data as encoding/json writes it: without insignificant
// whitespace and with HTML characters escaped. Hashing this form means a block
// keeps its hash after being sent as JSON.
func canonicalData(data json.RawMessage) (json.RawMessage, error) {
	canonical, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidData, err)
	}

	// encoding/json limits how deeply a document may be nested. A chain wraps
	// the data in more levels, so data close to the limit could be stored but
	// never decoded by a peer.
	if !json.Valid(slices.Concat([]byte("[[["), canonical, []byte("]]]"))) {
		return nil, fmt.Errorf("%w: nested too deeply", ErrInvalidData)
	}

	return canonical, nil
}
