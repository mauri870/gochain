#!/bin/sh
# Every 10 seconds miner 1 pays a coin to miner 2, through the node of miner 3
while sleep 10; do
	to=$(./bin/wallet address -key sim/miner2.key) &&
		./bin/wallet send -key sim/miner1.key -node http://localhost:3002 -to "$to" -amount 1 -data '"simulation"'
done
