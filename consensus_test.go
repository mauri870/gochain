package gochain

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var testParams = Params{Difficulty: 4}

type wallet struct {
	key     ed25519.PrivateKey
	address string
}

func newWallet(name byte) wallet {
	key := ed25519.NewKeyFromSeed([]byte(strings.Repeat(string(name), ed25519.SeedSize)))
	return wallet{key: key, address: Address(key.Public().(ed25519.PublicKey))}
}

var alice, bob, carol = newWallet('a'), newWallet('b'), newWallet('c')

func (w wallet) pay(t testing.TB, to wallet, amount, nonce uint64) Transaction {
	t.Helper()

	transaction := Transaction{To: to.address, Amount: amount, Nonce: nonce}
	if err := transaction.Sign(w.key); err != nil {
		t.Fatal(err)
	}

	return transaction
}

func mineBlock(t testing.TB, chain *BlockChain, miner wallet) Block {
	t.Helper()

	block, err := chain.Mine(context.Background(), miner.address)
	if err != nil {
		t.Fatal(err)
	}

	return block
}

// remine gives a modified block a valid proof of work, as an attacker would
func remine(t testing.TB, block *Block) {
	t.Helper()

	if err := mine(context.Background(), block, nil); err != nil {
		t.Fatal(err)
	}
}

// buildChain mines count blocks whose timestamps are spacing apart, ending in
// the past
func buildChain(t testing.TB, params Params, count int, spacing time.Duration) []Block {
	t.Helper()

	start := time.Now().Add(-time.Duration(count+1) * spacing)
	blocks := []Block{Genesis(params)}

	for i := 1; i <= count; i++ {
		block := Block{
			Index:        uint64(i),
			Timestamp:    start.Add(time.Duration(i) * spacing).UnixMilli(),
			Difficulty:   nextDifficulty(params, blocks),
			PreviousHash: blocks[i-1].Hash,
			Transactions: []Transaction{{To: alice.address, Amount: BlockReward, Nonce: uint64(i)}},
		}
		remine(t, &block)
		blocks = append(blocks, block)
	}

	return blocks
}

func TestValidate(t *testing.T) {
	chain := NewBlockChain(testParams)
	mineBlock(t, chain, alice)
	if err := chain.AddTransaction(alice.pay(t, bob, 10, 0)); err != nil {
		t.Fatal(err)
	}
	mineBlock(t, chain, alice)
	mineBlock(t, chain, alice)

	// block 2 holds the payment
	const paid = 2

	// forge changes block 2 and mines it again
	forge := func(change func(*Block)) func([]Block) []Block {
		return func(blocks []Block) []Block {
			change(&blocks[paid])
			remine(t, &blocks[paid])
			return blocks[:paid+1]
		}
	}
	keep := func(change func([]Block)) func([]Block) []Block {
		return func(blocks []Block) []Block {
			change(blocks)
			return blocks
		}
	}

	forged := alice.pay(t, bob, 10, 0)
	forged.Amount = 20

	stolen := bob.pay(t, carol, 1, 0)
	stolen.From = alice.address
	stolen.Nonce = 1

	for _, test := range []struct {
		name   string
		tamper func([]Block) []Block
		want   error
	}{
		{"untouched", func(b []Block) []Block { return b }, nil},
		{"empty", func([]Block) []Block { return nil }, ErrEmptyChain},
		{"missing genesis", func(b []Block) []Block { return b[1:] }, ErrInvalidGenesis},
		{"changed genesis", keep(func(b []Block) { b[0].Timestamp++ }), ErrInvalidGenesis},
		{"removed block", func(b []Block) []Block { return append(b[:1], b[2:]...) }, ErrInvalidIndex},
		{"changed without mining", keep(func(b []Block) { b[paid].Transactions[1].Amount = 20 }), ErrInvalidHash},
		{"changed and mined again", func(b []Block) []Block {
			b[1].Timestamp++
			remine(t, &b[1])
			return b
		}, ErrInvalidPreviousHash},
		{"easier difficulty", forge(func(b *Block) { b.Difficulty-- }), ErrInvalidDifficulty},
		{"harder difficulty", forge(func(b *Block) { b.Difficulty++ }), ErrInvalidDifficulty},
		{"too old", forge(func(b *Block) { b.Timestamp = 0 }), ErrInvalidTimestamp},
		{"from the future", forge(func(b *Block) { b.Timestamp = time.Now().Add(time.Hour).UnixMilli() }), ErrInvalidTimestamp},
		{"no transactions", forge(func(b *Block) { b.Transactions = nil }), ErrInvalidCoinbase},
		{"larger reward", forge(func(b *Block) { b.Transactions[0].Amount++ }), ErrInvalidCoinbase},
		{"wrong coinbase nonce", forge(func(b *Block) { b.Transactions[0].Nonce++ }), ErrInvalidCoinbase},
		{"coinbase data", forge(func(b *Block) { b.Transactions[0].Data = json.RawMessage(`1`) }), ErrInvalidCoinbase},
		{"coinbase address", forge(func(b *Block) { b.Transactions[0].To = strings.ToUpper(alice.address) }), ErrInvalidAddress},
		{"second coinbase", forge(func(b *Block) { b.Transactions = append(b.Transactions, b.Transactions[0]) }), ErrInvalidAddress},
		{"forged amount", forge(func(b *Block) { b.Transactions[1] = forged }), ErrInvalidSignature},
		{"signed by someone else", forge(func(b *Block) { b.Transactions = append(b.Transactions, stolen) }), ErrInvalidSignature},
		{"replayed transaction", forge(func(b *Block) { b.Transactions = append(b.Transactions, b.Transactions[1]) }), ErrInvalidNonce},
		{"overspend", forge(func(b *Block) { b.Transactions[1] = alice.pay(t, bob, 1000, 0) }), ErrInsufficientFunds},
		{"too many transactions", forge(func(b *Block) { b.Transactions = make([]Transaction, MaxTransactions+1) }), ErrTooManyTransactions},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := Validate(testParams, test.tamper(chain.Blocks())); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestInsufficientWork(t *testing.T) {
	chain := NewBlockChain(testParams)
	block := mineBlock(t, chain, alice)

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

func TestNextDifficulty(t *testing.T) {
	params := Params{Difficulty: 8, RetargetInterval: 5, BlockTime: 10 * time.Second}

	for _, test := range []struct {
		name       string
		length     int
		difficulty uint8
		spacing    time.Duration
		want       uint8
	}{
		{"between retargets", 9, 10, time.Second, 10},
		{"first window", 5, 10, time.Second, 10},
		{"fast", 10, 10, time.Second, 11},
		{"slow", 10, 10, time.Minute, 9},
		{"on time", 10, 10, 10 * time.Second, 10},
		{"lowest", 10, 8, time.Minute, 8},
		{"highest", 10, maxDifficulty, time.Second, maxDifficulty},
	} {
		chain := make([]Block, test.length)
		for i := range chain {
			chain[i] = Block{Difficulty: test.difficulty, Timestamp: int64(i) * test.spacing.Milliseconds()}
		}

		if got := nextDifficulty(params, chain); got != test.want {
			t.Errorf("%s: difficulty = %d, want %d", test.name, got, test.want)
		}
	}
}

func TestShorterChainWithMoreWorkWins(t *testing.T) {
	params := Params{Difficulty: 4, RetargetInterval: 5, BlockTime: 10 * time.Second}

	long := buildChain(t, params, 12, time.Minute)
	heavy := buildChain(t, params, 11, time.Millisecond)

	if totalWork(heavy).Cmp(totalWork(long)) <= 0 {
		t.Fatalf("work of the shorter chain = %s, want more than %s", totalWork(heavy), totalWork(long))
	}

	chain := NewBlockChain(params)
	if err := chain.Replace(long); err != nil {
		t.Fatal(err)
	}

	if err := chain.Replace(heavy); err != nil {
		t.Fatal(err)
	}

	if got, want := chain.Latest().Hash, heavy[len(heavy)-1].Hash; got != want {
		t.Errorf("latest hash = %s, want %s", got, want)
	}

	if err := chain.Replace(long); !errors.Is(err, ErrLessWork) {
		t.Errorf("error = %v, want %v", err, ErrLessWork)
	}
}
