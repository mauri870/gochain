package gochain

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

const maxDifficulty = 64

// Params are the rules that all nodes of a network must share
type Params struct {
	Difficulty uint8 // Difficulty is the number of leading zero bits of a block hash
}

// DefaultParams are the rules of the server
var DefaultParams = Params{Difficulty: 20}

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
	// ErrInvalidDifficulty indicates that a block does not use the required difficulty
	ErrInvalidDifficulty = errors.New("invalid difficulty")
	// ErrInsufficientWork indicates that a hash does not meet the difficulty
	ErrInsufficientWork = errors.New("insufficient proof of work")
)

var (
	// ErrKnownBlock indicates that a block is already part of the chain
	ErrKnownBlock = errors.New("block already known")
	// ErrNotExtending indicates that a block with a valid proof of work does
	// not follow the last block, so its chain has to be compared as a whole
	ErrNotExtending = errors.New("block does not extend the chain")

	errStaleTip = errors.New("the last block changed")
)

// BlockChain groups all Blocks in a chain. It is safe for concurrent use and
// must be created with NewBlockChain.
type BlockChain struct {
	params Params

	mu      sync.RWMutex // mu guards the fields below
	blocks  []Block
	changed chan struct{} // changed is closed when the last block changes
}

// NewBlockChain returns a new blockchain holding the genesis block
func NewBlockChain(params Params) *BlockChain {
	return &BlockChain{params: params, blocks: []Block{Genesis(params)}, changed: make(chan struct{})}
}

// Add appends a block mined elsewhere
func (c *BlockChain) Add(block Block) error {
	block = block.clone()

	// check the proof first, as it is cheap for us and costly to forge
	if err := checkProof(c.params, block); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if block.Index < uint64(len(c.blocks)) && c.blocks[block.Index].Hash == block.Hash {
		return ErrKnownBlock
	}

	tip := c.blocks[len(c.blocks)-1]
	if block.PreviousHash != tip.Hash {
		return ErrNotExtending
	}

	if err := validateNext(c.params, tip, block); err != nil {
		return err
	}

	c.blocks = append(c.blocks, block)
	close(c.changed)
	c.changed = make(chan struct{})

	return nil
}

// candidate returns the next block to mine, and a channel that is closed when
// it stops being the next one
func (c *BlockChain) candidate(data json.RawMessage) (Block, <-chan struct{}) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	tip := c.blocks[len(c.blocks)-1]
	block := Block{
		Index:        tip.Index + 1,
		Timestamp:    time.Now().UnixMilli(),
		Difficulty:   c.params.Difficulty,
		PreviousHash: tip.Hash,
		Data:         data,
	}

	return block.clone(), c.changed
}

// Mine creates a block holding data and adds it to the chain. If another block
// arrives first, it starts again on top of it.
func (c *BlockChain) Mine(ctx context.Context, data json.RawMessage) (Block, error) {
	data, err := canonicalData(data)
	if err != nil {
		return Block{}, err
	}

	for {
		block, changed := c.candidate(data)

		err := mine(ctx, &block, changed)
		if errors.Is(err, errStaleTip) {
			continue
		}
		if err != nil {
			return Block{}, err
		}

		// a known block means that someone else mined the very same one
		err = c.Add(block)
		if errors.Is(err, ErrNotExtending) || errors.Is(err, ErrKnownBlock) {
			continue
		}
		if err != nil {
			return Block{}, err
		}

		return block.clone(), nil
	}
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
func Validate(params Params, blocks []Block) error {
	if len(blocks) == 0 {
		return ErrEmptyChain
	}

	if !isGenesis(params, blocks[0]) {
		return ErrInvalidGenesis
	}

	for i := 1; i < len(blocks); i++ {
		if err := validateNext(params, blocks[i-1], blocks[i]); err != nil {
			return fmt.Errorf("block %d: %w", i, err)
		}
	}

	return nil
}

func isGenesis(params Params, block Block) bool {
	genesis := Genesis(params)

	return block.Index == genesis.Index &&
		block.Timestamp == genesis.Timestamp &&
		block.Difficulty == genesis.Difficulty &&
		block.Nonce == genesis.Nonce &&
		bytes.Equal(block.Data, genesis.Data) &&
		block.PreviousHash == genesis.PreviousHash &&
		block.Hash == genesis.Hash
}

// validateNext reports whether block can follow previous in a chain
func validateNext(params Params, previous, block Block) error {
	if block.Index != previous.Index+1 {
		return ErrInvalidIndex
	}

	if block.PreviousHash != previous.Hash {
		return ErrInvalidPreviousHash
	}

	if block.Difficulty != params.Difficulty {
		return ErrInvalidDifficulty
	}

	return checkProof(params, block)
}

// checkProof verifies what can be checked of a block on its own
func checkProof(params Params, block Block) error {
	hash, err := block.ComputeHash()
	if err != nil {
		return err
	}

	if block.Hash != hash {
		return ErrInvalidHash
	}

	if block.Difficulty < params.Difficulty || block.Difficulty > maxDifficulty {
		return ErrInvalidDifficulty
	}

	sum, err := hex.DecodeString(hash)
	if err != nil {
		return err
	}

	if leadingZeroBits(sum) < int(block.Difficulty) {
		return ErrInsufficientWork
	}

	return nil
}
