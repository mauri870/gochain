package gochain

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strings"
)

// ErrInvalidData indicates that the data of a block cannot be stored
var ErrInvalidData = errors.New("invalid block data")

// Block represents a record in a blockchain
type Block struct {
	Index        uint64          `json:"index"`        // Index is the position of the block in the chain
	Timestamp    int64           `json:"timestamp"`    // Timestamp is the unix time of the block creation, in milliseconds
	Difficulty   uint8           `json:"difficulty"`   // Difficulty is the number of leading zero bits the hash must have
	Data         json.RawMessage `json:"data"`         // Data is the JSON value of a record
	PreviousHash string          `json:"previousHash"` // PreviousHash is the hash of the previous block
	Nonce        uint64          `json:"nonce"`        // Nonce is varied by the miner until the hash meets the difficulty
	Hash         string          `json:"hash"`         // Hash is the hash identifier for a block
}

// Genesis returns the first block of every blockchain with these parameters. It
// is not mined, so that independent nodes agree on where the chain starts.
func Genesis(params Params) Block {
	genesis := Block{
		Difficulty:   params.Difficulty,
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
// The hashed bytes are the index, timestamp and difficulty as 8 byte
// big-endian integers, the previous hash, the data and last the nonce. Strings
// are prefixed by their length.
func (b Block) ComputeHash() (string, error) {
	header, err := b.header()
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256(header)

	return hex.EncodeToString(sum[:]), nil
}

// header returns the bytes that are hashed. The nonce is at the end, so that
// mining only rewrites the last 8 bytes.
func (b Block) header() ([]byte, error) {
	data, err := canonicalData(b.Data)
	if err != nil {
		return nil, err
	}

	var header []byte
	header = binary.BigEndian.AppendUint64(header, b.Index)
	header = binary.BigEndian.AppendUint64(header, uint64(b.Timestamp))
	header = binary.BigEndian.AppendUint64(header, uint64(b.Difficulty))
	header = appendString(header, b.PreviousHash)
	header = appendString(header, string(data))
	header = binary.BigEndian.AppendUint64(header, b.Nonce)

	return header, nil
}

// mine searches for a nonce that makes the hash of the block meet its
// difficulty. It gives up when ctx is done or stop is closed.
func mine(ctx context.Context, block *Block, stop <-chan struct{}) error {
	header, err := block.header()
	if err != nil {
		return err
	}

	for nonce := uint64(0); ; nonce++ {
		// checking on every attempt would cost more than the hash itself
		if nonce%4096 == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-stop:
				return errStaleTip
			default:
			}
		}

		binary.BigEndian.PutUint64(header[len(header)-8:], nonce)
		sum := sha256.Sum256(header)

		if leadingZeroBits(sum[:]) >= int(block.Difficulty) {
			block.Nonce = nonce
			block.Hash = hex.EncodeToString(sum[:])
			return nil
		}
	}
}

func leadingZeroBits(hash []byte) int {
	count := 0
	for _, b := range hash {
		count += bits.LeadingZeros8(b)
		if b != 0 {
			break
		}
	}

	return count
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
