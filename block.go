package gochain

import (
	"context"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"math/bits"
	"slices"
	"strings"
)

// Block represents a record in a blockchain
type Block struct {
	Index        uint64        `json:"index"`        // Index is the position of the block in the chain
	Timestamp    int64         `json:"timestamp"`    // Timestamp is the unix time of the block creation, in milliseconds
	Difficulty   uint8         `json:"difficulty"`   // Difficulty is the number of leading zero bits the hash must have
	PreviousHash string        `json:"previousHash"` // PreviousHash is the hash of the previous block
	Transactions []Transaction `json:"transactions"` // Transactions are the records of the block
	Nonce        uint64        `json:"nonce"`        // Nonce is varied by the miner until the hash meets the difficulty
	Hash         string        `json:"hash"`         // Hash is the hash identifier for a block
}

// Genesis returns the first block of every blockchain with these parameters. It
// holds no transactions and is not mined, so that independent nodes agree on
// where the chain starts.
func Genesis(params Params) Block {
	genesis := Block{
		Difficulty:   params.Difficulty,
		PreviousHash: strings.Repeat("0", 2*sha512.Size384),
	}

	hash, err := genesis.ComputeHash()
	if err != nil {
		panic(err) // unreachable: there is no data to reject
	}
	genesis.Hash = hash

	return genesis
}

// ComputeHash returns the SHA-384 of every field of the block except Hash.
//
// The hashed bytes are the index, timestamp and difficulty as 8 byte
// big-endian integers, the previous hash, the digest of the transactions and
// last the nonce. Strings are prefixed by their length.
func (b Block) ComputeHash() (string, error) {
	header, err := b.header()
	if err != nil {
		return "", err
	}

	sum := sha512.Sum384(header)

	return hex.EncodeToString(sum[:]), nil
}

// header returns the bytes that are hashed. The nonce is at the end, so that
// mining only rewrites the last 8 bytes.
func (b Block) header() ([]byte, error) {
	digest, err := digestTransactions(b.Transactions)
	if err != nil {
		return nil, err
	}

	var header []byte
	header = binary.BigEndian.AppendUint64(header, b.Index)
	header = binary.BigEndian.AppendUint64(header, uint64(b.Timestamp))
	header = binary.BigEndian.AppendUint64(header, uint64(b.Difficulty))
	header = appendString(header, b.PreviousHash)
	header = appendString(header, string(digest[:]))
	header = binary.BigEndian.AppendUint64(header, b.Nonce)

	return header, nil
}

// digestTransactions hashes the number of transactions followed by the signed
// bytes, the public key and the signature of each one
func digestTransactions(transactions []Transaction) ([sha512.Size384]byte, error) {
	var payload []byte
	payload = binary.BigEndian.AppendUint64(payload, uint64(len(transactions)))

	for _, t := range transactions {
		signed, err := t.signingBytes()
		if err != nil {
			return [sha512.Size384]byte{}, err
		}
		payload = appendString(payload, string(signed))
		payload = appendString(payload, string(t.PublicKey))
		payload = appendString(payload, string(t.Signature))
	}

	return sha512.Sum384(payload), nil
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
		sum := sha512.Sum384(header)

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

// clone returns a copy of the block that shares no memory with it
func (b Block) clone() Block {
	b.Transactions = slices.Clone(b.Transactions)
	for i, t := range b.Transactions {
		b.Transactions[i] = t.clone()
	}

	return b
}

func cloneBlocks(blocks []Block) []Block {
	cloned := make([]Block, len(blocks))
	for i, block := range blocks {
		cloned[i] = block.clone()
	}

	return cloned
}
