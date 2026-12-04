#!/usr/bin/env bash
# Builds examples/basic, starts it, runs tools/probe against it, stops it.
# Exits non-zero if the probe fails. Run from anywhere inside the repo.
set -euo pipefail
cd "$(dirname "$0")/.."

addr=127.0.0.1:25565
bin=$(mktemp -d)
trap 'kill "${pid:-}" 2>/dev/null || true; rm -rf "$bin"' EXIT

go build -o "$bin/basic" ./examples/basic
go build -o "$bin/probe" ./tools/probe

"$bin/basic" >"$bin/server.log" 2>&1 &
pid=$!

for _ in $(seq 50); do
	if (echo >"/dev/tcp/${addr%:*}/${addr#*:}") 2>/dev/null; then break; fi
	sleep 0.1
done

if ! "$bin/probe" -addr "$addr"; then
	echo "--- server log" >&2
	cat "$bin/server.log" >&2
	exit 1
fi
