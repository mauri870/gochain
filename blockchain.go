package gochain

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// maxPending is the largest number of transactions waiting to be mined
const maxPending = 1000

var (
	// ErrKnownBlock indicates that a block is already part of the chain
	ErrKnownBlock = errors.New("block already known")
	// ErrNotExtending indicates that a block with a valid proof of work does
	// not follow the last block, so its chain has to be compared as a whole
	ErrNotExtending = errors.New("block does not extend the chain")
	// ErrLessWork indicates that a chain does not have more work than the current one
	ErrLessWork = errors.New("chain does not have more work")
	// ErrKnownTransaction indicates that a transaction is already pending
	ErrKnownTransaction = errors.New("transaction already pending")
	// ErrPoolFull indicates that no more transactions can wait to be mined
	ErrPoolFull = errors.New("too many pending transactions")

	errStaleTip = errors.New("the last block changed")
)

// BlockChain groups all Blocks in a chain, the accounts that result from them
// and the transactions waiting to be mined. It is safe for concurrent use and
// must be created with NewBlockChain.
type BlockChain struct {
	params Params

	mu       sync.RWMutex // mu guards the fields below
	blocks   []Block
	accounts ledger
	pending  []Transaction
	changed  chan struct{} // changed is closed when the last block changes
}

// NewBlockChain returns a new blockchain holding the genesis block
func NewBlockChain(params Params) *BlockChain {
	return &BlockChain{
		params:   params,
		blocks:   []Block{Genesis(params)},
		accounts: ledger{},
		changed:  make(chan struct{}),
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

	return cloneBlocks(c.blocks)
}

// Pending returns the transactions waiting to be mined, in order
func (c *BlockChain) Pending() []Transaction {
	c.mu.RLock()
	defer c.mu.RUnlock()

	pending := make([]Transaction, len(c.pending))
	for i, t := range c.pending {
		pending[i] = t.clone()
	}

	return pending
}

// Account returns the confirmed balance of an address and the nonce its next
// transaction must have, counting the pending ones
func (c *BlockChain) Account(address string) (balance, nonce uint64, err error) {
	if _, err := parseAddress(address); err != nil {
		return 0, 0, err
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	confirmed := c.accounts[address]
	nonce = confirmed.nonce
	for _, t := range c.pending {
		if t.From == address {
			nonce++
		}
	}

	return confirmed.balance, nonce, nil
}

// AddTransaction queues a signed transaction to be mined
func (c *BlockChain) AddTransaction(t Transaction) error {
	data, err := canonicalData(t.Data)
	if err != nil {
		return err
	}
	t.Data = data

	if err := t.verify(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return c.addPending(t)
}

// addPending appends a verified transaction if it is valid after the confirmed
// and pending ones. Amounts still pending cannot be spent by the receiver.
// c.mu must be held.
func (c *BlockChain) addPending(t Transaction) error {
	id, err := t.ID()
	if err != nil {
		return err
	}

	sender := c.accounts[t.From]
	for _, other := range c.pending {
		if other.From != t.From {
			continue
		}

		// computing an ID is costly, and only a transaction with the same
		// nonce can have the same one
		if other.Nonce == t.Nonce {
			otherID, err := other.ID()
			if err != nil {
				return err
			}
			if otherID == id {
				return ErrKnownTransaction
			}
		}

		sender.nonce++
		sender.balance -= other.Amount
	}

	if t.Nonce != sender.nonce {
		return ErrInvalidNonce
	}

	if t.Amount > sender.balance {
		return ErrInsufficientFunds
	}

	if len(c.pending) >= maxPending {
		return ErrPoolFull
	}

	c.pending = append(c.pending, t)

	return nil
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

	accounts := c.accounts.clone()
	if err := validateNext(c.params, c.blocks, accounts, block); err != nil {
		return err
	}

	c.blocks = append(c.blocks, block)
	c.accounts = accounts
	c.tipChanged(nil)

	return nil
}

// Replace switches to another chain if it is valid and has more work. The
// transactions that are only in the abandoned blocks become pending again.
func (c *BlockChain) Replace(blocks []Block) error {
	blocks = cloneBlocks(blocks)

	// compare the claimed work before the costly validation of the chain,
	// which also verifies the claim
	if !c.hasLessWorkThan(blocks) {
		return ErrLessWork
	}

	accounts, err := replay(c.params, blocks)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// the chain can have grown while validating
	if totalWork(blocks).Cmp(totalWork(c.blocks)) <= 0 {
		return ErrLessWork
	}

	fork := 0
	for fork < len(c.blocks) && fork < len(blocks) && c.blocks[fork].Hash == blocks[fork].Hash {
		fork++
	}

	var orphaned []Transaction
	for _, block := range c.blocks[fork:] {
		orphaned = append(orphaned, block.Transactions[1:]...)
	}

	c.blocks = blocks
	c.accounts = accounts
	c.tipChanged(orphaned)

	return nil
}

func (c *BlockChain) hasLessWorkThan(blocks []Block) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return totalWork(blocks).Cmp(totalWork(c.blocks)) > 0
}

// tipChanged drops the pending transactions that are no longer valid and wakes
// up miners. c.mu must be held.
func (c *BlockChain) tipChanged(orphaned []Transaction) {
	// orphaned transactions were sent before the pending ones
	previous := slices.Concat(orphaned, c.pending)
	c.pending = nil
	for _, t := range previous {
		// an error means the transaction was mined or is no longer possible
		_ = c.addPending(t)
	}

	close(c.changed)
	c.changed = make(chan struct{})
}

// candidate returns the next block to mine, and a channel that is closed when
// it stops being the next one
func (c *BlockChain) candidate(miner string) (Block, <-chan struct{}) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	tip := c.blocks[len(c.blocks)-1]
	coinbase := Transaction{To: miner, Amount: BlockReward, Nonce: tip.Index + 1}
	count := min(len(c.pending), MaxTransactions-1)

	block := Block{
		Index:        tip.Index + 1,
		Timestamp:    max(time.Now().UnixMilli(), medianTime(c.blocks)+1),
		Difficulty:   nextDifficulty(c.params, c.blocks),
		PreviousHash: tip.Hash,
		Transactions: append([]Transaction{coinbase}, c.pending[:count]...),
	}

	return block.clone(), c.changed
}

// Mine creates a block with the pending transactions, paying the reward to
// miner, and adds it to the chain. If another block arrives first, it starts
// again on top of it.
func (c *BlockChain) Mine(ctx context.Context, miner string) (Block, error) {
	if _, err := parseAddress(miner); err != nil {
		return Block{}, err
	}

	for {
		block, changed := c.candidate(miner)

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
