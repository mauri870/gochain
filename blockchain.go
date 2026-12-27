package gochain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	// ErrEmptyChain indicates that a chain has no blocks
	ErrEmptyChain = errors.New("empty chain")
	// ErrInvalidGenesis indicates that a chain does not start with the genesis block
	ErrInvalidGenesis = errors.New("invalid genesis block")
	// ErrInvalidIndex indicates that a block does not follow the index of the previous one
	ErrInvalidIndex = errors.New("invalid block index")
	// ErrInvalidPreviousHash indicates that a block does not link to the previous one
	ErrInvalidPreviousHash = errors.New("invalid previous hash")
	// ErrInvalidHash indicates that the hash of a block does not match its contents
	ErrInvalidHash = errors.New("invalid block hash")
)

// BlockChain groups all Blocks in a chain. It is safe for concurrent use and
// must be created with NewBlockChain.
type BlockChain struct {
	mu     sync.RWMutex
	blocks []Block
}

// NewBlockChain returns a new blockchain holding the genesis block
func NewBlockChain() *BlockChain {
	return &BlockChain{blocks: []Block{Genesis()}}
}

// Append creates a block holding data and adds it to the end of the chain
func (c *BlockChain) Append(data json.RawMessage) (Block, error) {
	data, err := canonicalData(data)
	if err != nil {
		return Block{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	previous := c.blocks[len(c.blocks)-1]
	block := Block{
		Index:        previous.Index + 1,
		Timestamp:    time.Now().Unix(),
		Data:         data,
		PreviousHash: previous.Hash,
	}

	block.Hash, err = block.ComputeHash()
	if err != nil {
		return Block{}, err
	}

	c.blocks = append(c.blocks, block)

	return block.clone(), nil
}

// Latest returns the last block of the chain
func (c *BlockChain) Latest() Block {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.blocks[len(c.blocks)-1].clone()
}

// Blocks returns a copy of the chain, starting at the genesis block
func (c *BlockChain) Blocks() []Block {
	c.mu.RLock()
	defer c.mu.RUnlock()

	blocks := make([]Block, len(c.blocks))
	for i, block := range c.blocks {
		blocks[i] = block.clone()
	}

	return blocks
}

// Validate reports whether blocks form a valid chain
func Validate(blocks []Block) error {
	if len(blocks) == 0 {
		return ErrEmptyChain
	}

	if !isGenesis(blocks[0]) {
		return ErrInvalidGenesis
	}

	for i := 1; i < len(blocks); i++ {
		if err := validateNext(blocks[i-1], blocks[i]); err != nil {
			return fmt.Errorf("block %d: %w", i, err)
		}
	}

	return nil
}

func isGenesis(block Block) bool {
	genesis := Genesis()

	return block.Index == genesis.Index &&
		block.Timestamp == genesis.Timestamp &&
		bytes.Equal(block.Data, genesis.Data) &&
		block.PreviousHash == genesis.PreviousHash &&
		block.Hash == genesis.Hash
}

// validateNext reports whether block can follow previous in a chain
func validateNext(previous, block Block) error {
	if block.Index != previous.Index+1 {
		return ErrInvalidIndex
	}

	if block.PreviousHash != previous.Hash {
		return ErrInvalidPreviousHash
	}

	hash, err := block.ComputeHash()
	if err != nil {
		return err
	}

	if block.Hash != hash {
		return ErrInvalidHash
	}

	return nil
}
