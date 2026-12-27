A simple Blockchain implementation in Go

> A blockchain – originally block chain – is a distributed database that maintains a continuously growing list of ordered records called blocks. Each block contains a timestamp and a link to a previous block. By design, blockchains are inherently resistant to modification of the data — once recorded, the data in a block cannot be altered retroactively. Blockchains are "an open, distributed ledger that can record transactions between two parties efficiently and in a verifiable and permanent way. The ledger itself can also be programmed to trigger transactions automatically." [Wikipedia](https://en.wikipedia.org/wiki/Blockchain_(database))

This is a project for learning how a blockchain works. The chain is kept in memory, and nodes synchronize with their peers.

- [x] A HTTP API for showing and inserting blocks and peers
- [x] Blocks linked by hash, and validation of a whole chain
- [x] Proof of work
- [x] Peer-to-peer synchronization
- [x] Signed transactions

## Installation
Go 1.27.5 or newer is required.
```
git clone https://github.com/mauri870/gochain
cd gochain
make
```
This generates the `server` and `wallet` binaries in the bin folder. To start the HTTP server run:
```
./bin/server --address "localhost:3000"
```

## Trying it out
Create two accounts, and start a node that pays mining rewards to the first one:
```
A=$(./bin/wallet keygen -key a.key)
B=$(./bin/wallet keygen -key b.key)
./bin/server -miner $A &
```
Mine a block to earn a reward, send part of it and mine again to confirm the payment:
```
curl -X POST localhost:3000/api/mine-block
./bin/wallet send -key a.key -to $B -amount 10 -data '{"note": "hi!"}'
curl -X POST localhost:3000/api/mine-block
./bin/wallet balance -key b.key
```
A key file holds the private key of an account without encryption.

To run a second node on the same machine, and connect it to the first:
```
./bin/server -address localhost:3001 &
sleep 1
curl -X POST localhost:3001/api/add-peer -d '{"peer": "http://localhost:3000"}'
```

## Simulation
The [Procfile](Procfile) runs three miners connected to each other on ports 3000 to 3002, and a process that sends a payment from the first to the second every 10 seconds. It is run by [goreman](https://github.com/mattn/goreman), a tool dependency in `go.mod`, so there is nothing to install:
```
make simulate
```
This builds the binaries and runs `go tool goreman start`.
In the logs, `Mined block` is a node extending the chain, `Confirmed in block` is a payment that this block includes, `Received block` is a block arriving from a peer, and `Switched to the chain` is a node giving up its own blocks for a chain with more work. The last one is rare here, as blocks cross localhost before another miner finds a competing one. Compare the nodes with `curl localhost:3000/api/blocks`.

Each miner keeps one CPU core busy until you stop it with Ctrl-C. The chains are lost when it stops, and the keys stay in `sim/`.

## Server flags
- `-address` - the address to listen on, `localhost:3000` by default
- `-url` - the URL peers reach this node at, derived from `-address` when it names a host
- `-miner` - the account that receives mining rewards
- `-mine` - mine continuously, requires `-miner`
- `-peers` - comma separated URLs of peers to connect to at startup

The API has no authentication: anyone who can reach it can add peers and make the node mine. Think twice before listening on a public address.

## Cryptography
The choices follow CNSA 2.0, the NSA algorithm suite, after the NSA [advised](https://words.filippo.io/nsa-advisory/) moving to post-quantum algorithms:
- Transactions are signed with ML-DSA-87 ([FIPS 204](https://nvlpubs.nist.gov/nistpubs/FIPS/NIST.FIPS.204.pdf)), from the Go standard library
- Hashes are SHA-384
- An address is the SHA-384 of a public key

The signatures are large: each signed transaction takes about 10 KB before its data.

Two things are not covered. A quantum computer would mine faster than a classical one, which a different hash does not prevent. Nodes talk over plain HTTP: nothing on the chain is secret and every block is verified, but someone on the network can drop or delay messages.

## Rules

A block is accepted if:
- its index and `previousHash` follow the previous block
- its `hash` is the SHA-384 of all the other fields, in the encoding documented on `Block.ComputeHash`
- the hash starts with `difficulty` zero bits
- its first transaction is the coinbase, paying 50 to the miner, and there are at most 100 transactions
- every other transaction has an ML-DSA-87 signature of its sender, has the next nonce of that account, and does not spend more than the balance
- its timestamp is later than the median of the last 11 blocks and at most 2 minutes in the future

The difficulty starts at 24 bits, about 4 seconds of work for one core of a recent CPU. Every 10 blocks it goes up by one if they were mined more than twice as fast as one per 10 seconds, and down by one if more than twice as slow, but never below 24. The time to find a block varies a lot around these averages.

Of two valid chains, the one with more total work wins, which is not necessarily the longer one. Transactions that were only in the abandoned blocks become pending again. A block can therefore be undone: the more blocks are built on top of it, the less likely that is.

## Server endpoints

`GET /api/blocks` Returns `{"blocks": [...]}`, starting at the genesis block, which is the same on every node. Each block is composed of:
- `index` - the position of the block in the chain
- `timestamp` - the unix time of the block creation, in milliseconds
- `difficulty` and `nonce` - the proof of work
- `transactions` - a list of `from`, `to`, `amount`, `nonce`, `data`, `publicKey` and `signature`, where `data` is any JSON value of at most 4096 bytes, and the key and signature are in base64
- `previousHash` - the hash of the previous block
- `hash` - the hash of the block

`POST /api/blocks` Receives a block announced by a peer

`GET /api/transactions` Returns `{"transactions": [...]}`, the pending ones

`POST /api/transactions` Queues a signed transaction and returns `{"id": "..."}`

`GET /api/accounts/{address}` Returns `{"balance": 0, "nonce": 0}`: the confirmed balance, and the nonce for the next transaction

`GET /api/peers` Returns `{"peers": [...]}`, the registered peer addresses

`POST /api/add-peer` Connects to a peer, which is asked to connect back
- Receives a JSON body: `{"peer": "http://localhost:3001"}`

`POST /api/mine-block` Mines a block with the pending transactions and returns it
- Receives an optional JSON body naming who gets the reward: `{"miner": "<address>"}`, `-miner` by default

Request bodies are limited to 2 MiB. Errors are returned as `{"error": "..."}`.

## Limitations
- Synchronizing downloads the whole chain of a peer, up to 256 MiB
- The timestamp and difficulty rules do not resist a miner who manipulates timestamps (time warp)
- A transaction has no network identifier, so it is valid on every gochain network where the sender has the funds and nonce
