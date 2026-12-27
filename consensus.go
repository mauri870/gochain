package gochain

import (
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"time"
)

const (
	// BlockReward is the amount a miner receives for a block
	BlockReward = 50
	// MaxTransactions is the largest number of transactions in a block,
	// including the coinbase
	MaxTransactions = 100

	maxDifficulty   = 64
	medianTimeSpan  = 11
	maxFutureOffset = 2 * time.Minute
)

// Params are the rules that all nodes of a network must share
type Params struct {
	Difficulty       uint8         // Difficulty is the initial and lowest number of leading zero bits
	RetargetInterval uint64        // RetargetInterval is the number of blocks between difficulty changes, 0 disables them
	BlockTime        time.Duration // BlockTime is the desired time between blocks
}

// DefaultParams are the rules of the server
var DefaultParams = Params{
	Difficulty:       24,
	RetargetInterval: 10,
	BlockTime:        10 * time.Second,
}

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
	// ErrInvalidTimestamp indicates that a block is too old or from the future
	ErrInvalidTimestamp = errors.New("invalid timestamp")
	// ErrInvalidCoinbase indicates that a block does not start with a correct reward
	ErrInvalidCoinbase = errors.New("invalid coinbase")
	// ErrTooManyTransactions indicates that a block is too large
	ErrTooManyTransactions = errors.New("too many transactions")
	// ErrInvalidNonce indicates that a transaction is replayed or out of order
	ErrInvalidNonce = errors.New("invalid transaction nonce")
	// ErrInsufficientFunds indicates that the sender cannot pay the amount
	ErrInsufficientFunds = errors.New("insufficient funds")
)

type account struct {
	balance uint64
	nonce   uint64 // nonce is the number of transactions sent
}

// ledger holds the accounts that result from the transactions of a chain
type ledger map[string]account

// transfer applies a transaction that is already verified. The sum of all
// balances is the rewards paid so far, so the addition cannot overflow.
func (l ledger) transfer(t Transaction) error {
	sender := l[t.From]
	if t.Nonce != sender.nonce {
		return ErrInvalidNonce
	}

	if t.Amount > sender.balance {
		return ErrInsufficientFunds
	}

	sender.balance -= t.Amount
	sender.nonce++
	l[t.From] = sender

	receiver := l[t.To]
	receiver.balance += t.Amount
	l[t.To] = receiver

	return nil
}

// apply adds the effect of the transactions of a block to the ledger. On error
// the ledger is left partially modified.
func (l ledger) apply(block Block) error {
	if len(block.Transactions) > MaxTransactions {
		return ErrTooManyTransactions
	}

	if len(block.Transactions) == 0 {
		return ErrInvalidCoinbase
	}

	coinbase := block.Transactions[0]
	data, err := canonicalData(coinbase.Data)
	if err != nil {
		return err
	}

	// the nonce is the block index, so that no two coinbases are the same
	if coinbase.From != "" || len(coinbase.PublicKey) != 0 || len(coinbase.Signature) != 0 || string(data) != "null" ||
		coinbase.Amount != BlockReward || coinbase.Nonce != block.Index {
		return ErrInvalidCoinbase
	}

	if err := checkAddress(coinbase.To); err != nil {
		return err
	}

	miner := l[coinbase.To]
	miner.balance += coinbase.Amount
	l[coinbase.To] = miner

	for _, t := range block.Transactions[1:] {
		if err := t.verify(); err != nil {
			return err
		}

		if err := l.transfer(t); err != nil {
			return err
		}
	}

	return nil
}

func (l ledger) clone() ledger {
	return maps.Clone(l)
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

// nextDifficulty returns the difficulty of the block that follows chain. Every
// RetargetInterval blocks it moves by one bit, which halves or doubles the
// expected work, if the last blocks were twice as fast or as slow as desired.
func nextDifficulty(params Params, chain []Block) uint8 {
	index := uint64(len(chain))
	difficulty := chain[index-1].Difficulty

	// the first window is skipped, as it would measure from the genesis block
	interval := params.RetargetInterval
	if interval < 2 || index <= interval || index%interval != 0 {
		return difficulty
	}

	elapsed := time.Duration(chain[index-1].Timestamp-chain[index-interval].Timestamp) * time.Millisecond
	expected := time.Duration(interval-1) * params.BlockTime

	switch {
	case elapsed < expected/2 && difficulty < maxDifficulty:
		return difficulty + 1
	case elapsed > expected*2 && difficulty > params.Difficulty:
		return difficulty - 1
	}

	return difficulty
}

// medianTime is the median timestamp of the last blocks. A new block must be
// later than it, which stops a miner from moving time backwards.
func medianTime(chain []Block) int64 {
	recent := chain[max(0, len(chain)-medianTimeSpan):]

	timestamps := make([]int64, len(recent))
	for i, block := range recent {
		timestamps[i] = block.Timestamp
	}
	slices.Sort(timestamps)

	return timestamps[len(timestamps)/2]
}

// validateNext reports whether block can follow chain, and applies it to the
// ledger of chain. On error the ledger is left partially modified.
func validateNext(params Params, chain []Block, accounts ledger, block Block) error {
	previous := chain[len(chain)-1]

	if block.Index != previous.Index+1 {
		return ErrInvalidIndex
	}

	if block.PreviousHash != previous.Hash {
		return ErrInvalidPreviousHash
	}

	if block.Difficulty != nextDifficulty(params, chain) {
		return ErrInvalidDifficulty
	}

	if block.Timestamp <= medianTime(chain) || block.Timestamp > time.Now().Add(maxFutureOffset).UnixMilli() {
		return ErrInvalidTimestamp
	}

	if err := checkProof(params, block); err != nil {
		return err
	}

	return accounts.apply(block)
}

// replay validates a whole chain and returns the resulting accounts
func replay(params Params, blocks []Block) (ledger, error) {
	if len(blocks) == 0 {
		return nil, ErrEmptyChain
	}

	genesis := Genesis(params)
	hash, err := blocks[0].ComputeHash()
	if err != nil || hash != genesis.Hash || blocks[0].Hash != genesis.Hash {
		return nil, ErrInvalidGenesis
	}

	accounts := ledger{}
	for i := 1; i < len(blocks); i++ {
		if err := validateNext(params, blocks[:i], accounts, blocks[i]); err != nil {
			return nil, fmt.Errorf("block %d: %w", i, err)
		}
	}

	return accounts, nil
}

// Validate reports whether blocks form a valid chain
func Validate(params Params, blocks []Block) error {
	_, err := replay(params, blocks)
	return err
}

// totalWork is the expected number of hashes needed to mine the chain
func totalWork(blocks []Block) *big.Int {
	total := new(big.Int)
	for i := 1; i < len(blocks); i++ {
		difficulty := min(blocks[i].Difficulty, maxDifficulty)
		total.Add(total, new(big.Int).Lsh(big.NewInt(1), uint(difficulty)))
	}

	return total
}
