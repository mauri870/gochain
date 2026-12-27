#!/bin/sh
# Every 10 seconds miner 1 pays a coin to miner 2, through the node of miner 3
amount=1

while sleep 10; do
	from=$(./bin/wallet address -key sim/miner1.key) &&
		to=$(./bin/wallet address -key sim/miner2.key) || continue

	# the start of an address or ID is enough to tell them apart
	if id=$(./bin/wallet send -key sim/miner1.key -node http://localhost:3002 -to "$to" -amount "$amount" -data '"simulation"'); then
		printf 'sent %s coin from miner1 (%.12s) to miner2 (%.12s), transaction %.12s is pending\n' "$amount" "$from" "$to" "$id"
	else
		echo "could not send $amount coin from miner1 to miner2"
	fi
done
