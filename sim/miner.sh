#!/bin/sh
# Starts a mining node: miner.sh <number> <port> <peer port>...
set -e

number=$1
port=$2
shift 2

key=sim/miner$number.key
[ -f "$key" ] || ./bin/wallet keygen -key "$key" >/dev/null

peers=
for peer; do
	peers=$peers,http://localhost:$peer
done

exec ./bin/server -address "localhost:$port" -miner "$(./bin/wallet address -key "$key")" -mine -peers "$peers"
