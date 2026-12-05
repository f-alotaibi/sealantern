#!/usr/bin/env bash
# Builds examples/basic and tools/probe, then for each configuration
# (compression off, compression on) starts the server and runs the probe
# twice: the normal flow, and -hostile (malicious packets first, then the
# normal flow). Exits non-zero if any run fails. Run from anywhere in the repo.
set -euo pipefail
cd "$(dirname "$0")/.."

addr=127.0.0.1:25565
work=$(mktemp -d)
pid=
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT

go build -o "$work/basic" ./examples/basic
go build -o "$work/probe" ./tools/probe

run() {
	local name=$1 compression=$2 dir="$work/$1"
	mkdir -p "$dir"
	cat >"$dir/config.json" <<-EOF
		{
		  "listen_address": "$addr",
		  "logs": false,
		  "enable_compression": $compression,
		  "compression_threshold": 64,
		  "compression_level": -1,
		  "info_fowarding": "offline",
		  "connections_per_second": 1000,
		  "connection_burst": 1000,
		  "logins_per_second": 1000,
		  "login_burst": 1000
		}
	EOF
	(cd "$dir" && exec "$work/basic" >server.log 2>&1) &
	pid=$!
	for _ in $(seq 50); do
		if (echo >"/dev/tcp/${addr%:*}/${addr#*:}") 2>/dev/null; then break; fi
		sleep 0.1
	done

	echo "== $name"
	for flags in "" "-hostile"; do
		if ! "$work/probe" -addr "$addr" $flags; then
			echo "--- server log ($name)" >&2
			cat "$dir/server.log" >&2
			exit 1
		fi
	done
	if ! kill -0 "$pid" 2>/dev/null; then
		echo "server ($name) exited during the probe" >&2
		cat "$dir/server.log" >&2
		exit 1
	fi
	kill "$pid"
	wait "$pid" 2>/dev/null || true
	pid=
}

run uncompressed false
run compressed true
