A simple Blockchain implementation in Go

> A blockchain – originally block chain – is a distributed database that maintains a continuously growing list of ordered records called blocks. Each block contains a timestamp and a link to a previous block. By design, blockchains are inherently resistant to modification of the data — once recorded, the data in a block cannot be altered retroactively. Blockchains are "an open, distributed ledger that can record transactions between two parties efficiently and in a verifiable and permanent way. The ledger itself can also be programmed to trigger transactions automatically." [Wikipedia](https://en.wikipedia.org/wiki/Blockchain_(database))

This is a project for learning how a blockchain works. The chain is kept in memory, and nodes do not talk to each other yet.

- [x] A HTTP API for showing and inserting blocks and peers
- [x] Blocks linked by hash, and validation of a whole chain
- [x] Proof of work
- [ ] Peer-to-peer synchronization
- [ ] Signed transactions

## Installation
Go 1.27 or newer is required.
```
git clone https://github.com/mauri870/gochain
cd gochain
make
```
This generates a binary in the bin folder. To start the HTTP server run:
```
./bin/server --address ":3000"
```

## Rules

A block is accepted if:
- its index and `previousHash` follow the previous block
- its `hash` is the SHA-256 of all the other fields, in the encoding documented on `Block.ComputeHash`
- the hash starts with `difficulty` zero bits

The difficulty is fixed at 20 bits.

## Server endpoints

`GET /api/blocks` Returns `{"blocks": [...]}`, starting at the genesis block, which is the same on every node. Each block is composed of:
- `index` - the position of the block in the chain
- `timestamp` - the unix time of the block creation, in milliseconds
- `difficulty` and `nonce` - the proof of work
- `data` - any JSON value
- `previousHash` - the hash of the previous block
- `hash` - the hash of the block

`GET /api/peers` Returns `{"peers": [...]}`, the registered peer addresses

`POST /api/add-peer` Registers a peer. Nothing is sent to it yet
- Receives a JSON body: `{"peer": "http://localhost:9000"}`

`POST /api/mine-block` Creates a block and returns it
- Receives a JSON body: `{"data": "hi!"}`

Request bodies are limited to 1 MiB. Errors are returned as `{"error": "..."}`.
