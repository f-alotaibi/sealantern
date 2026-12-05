# Roadmap

Direction: a Minestom-style library for 1.8.x (protocol 47) in Go. See
`AGENTS.md` for the principles. Items are roughly in priority order within
each section. Each one should be its own PR with tests.

## Next steps (in order)

Work through these in order; each step unblocks or protects the next. The
sections below describe the items in detail. Every step is its own branch
with tests, and `-hostile` probe cases for anything a client can abuse.

**Phase 0: Housekeeping**
1. **Done.** Push `main` and confirm the GitHub Actions run is green.

**Phase 1: Abuse protection (ideas from minekube/Gate, reimplemented:
Gate is Apache-2.0, so no code is copied)**

2. **Done.** Group IPv6 addresses by /64 (and consider /24 for IPv4) in the per-IP
   connection limit. One IPv6 user usually controls a /64, which bypasses
   an exact-address limit.
3. **Done** (`max_packets_per_second`). Per-connection packet rate limit (Gate's default: 500 packets/s over a
   7 s window; disconnect when exceeded), together with `socket.Prepare` in
   the handlers' broadcast loops. Many client packets (arm swing, entity
   actions) are rebroadcast to every player, so a flood is amplified by the
   player count.
4. **Done** (`connections_per_second`, `logins_per_second`). Connection and login rate quotas per address range (Gate's defaults:
   5 connections/s with a burst of 10, and 0.4 logins/s with a burst of 3).
   This stops connect/leave churn and login floods; a join costs 2–6 ms of
   CPU for chunks.

**Phase 2: Small robustness and performance items**

5. **Done.** Recover panics in packet encoding (today a panic in a broadcast drops
   the sender's connection), log at debug level when a decoder leaves
   bytes unread, and reuse one zlib reader per connection for
   decompression.
6. **Done.** A shared pool for large buffers: a join allocated 28 MB
   (chunk packets regrew their encode buffer by doubling every time). Size
   hints plus a small shared free list cut a join to 1.7 ms and 11 MB
   (3.4 ms and 12 MB compressed, from 5.8 ms and 32 MB).

**Phase 3: Foundations** (see "Foundations" below)

7. Server options instead of globals.
8. Lifecycle: `Start(ctx)` / `Shutdown(ctx)`.
9. Integration tests in `go test`, reusing the probe's normal and
   `-hostile` flows. They are the safety net for Phase 4.

**Phase 4: Threading**

10. Instance ownership, with time without a tick and a scheduler. This
    fixes known issue 1 and removes the interim locks.

**Phase 5: Features** (see "Minestom-style features" below)

11. The entity model, with tracking by view distance (also the biggest
    remaining performance win).
12. The event tree.
13. Commands, then inventories and block handlers.
14. Instance types and chunk generators, with the compressed-chunk cache.
15. Online mode with encryption.

Tagged releases and a `CHANGELOG.md` start after Phase 4, when the API
settles.

## Known issues

Fixes need a regression test.

1. **Data races on shared state.** There is no consistent threading model
   yet. The fatal ones are fixed: world maps, the instance list and each
   player's known-chunk set are locked, player registries use a lock plus
   a snapshot, and player position goes through `Position`/`SetPosition`.
   Other player fields (health, inventory, settings, metadata, team) are
   still shared between connection, tick and keepalive goroutines without
   synchronisation. These races are not fatal but can produce torn or
   stale values. The proper fix is "Instance ownership" below, which also
   lets the interim locks go.

## Foundations (do these before big features)

- **Server options instead of globals.** `config.LanternConfig` is a global
  read from `./config.json`, and it panics if the file is missing. Packet
  and handler registries are package-level maps, so only one server per
  process is possible. Tunables are package variables or constants
  (`socket.FlushDelay`, `stream.MaxNBTBytes`, timeouts, queue limit).
  Target: `sealantern.New(sealantern.Options{...})`, with config-file
  loading as an optional helper, registries owned by the server, and the
  tunables as options. `config.Parse` already applies defaults and
  validates; options would build on it.
- **Lifecycle.** `Start` blocks forever and calls `os.Exit` on listen
  failure. Target: `Start(ctx) error` / `Shutdown(ctx)`, which closes the
  listener, kicks players with a message and stops the goroutines.
- **Instance ownership (threading model).** Each instance gets one goroutine
  that owns its state: world, players in it, NPCs. Packet handlers and
  other goroutines send it work through a queue instead of changing state
  directly. It handles work **as soon as it arrives**, with no fixed rate
  and no added latency. This fixes known issue 1 without locks in game
  code; the world map mutex can then go. Network I/O stays on the
  per-connection reader and writer goroutines. Document the model in
  `AGENTS.md` once it lands.
- **Time without a tick.** The 1.8 client runs its own 20 TPS loop and
  doesn't need the server to tick. Durations (hit immunity, cooldowns,
  effects) are timestamps, e.g. `now - lastHurt < 500ms`, and protocol
  units given per tick (velocity, world time) are converted from elapsed
  time. A wall-clock scheduler for user code
  (`RunAfter(d, fn)`, `RepeatEvery(d, fn)`) runs its callbacks on the
  instance's goroutine. The current 500 ms "tick" that streams chunks
  becomes scheduler work or happens on movement.
- **Optional simulation step, later.** Only when server-side simulation
  arrives (mob AI, projectiles, item and falling-block physics) do
  instances that contain simulated entities need a fixed-rate step. Below
  the client's 20/s, entities visibly stutter. It runs on the same
  instance goroutine. Instances with nothing to simulate, like lobbies,
  pay nothing. Measure ms per step and don't catch up when behind.
- **Integration tests in `go test`.** `sealantern/login_test.go` already
  runs a real `Core` on a loopback listener. Once options replace globals,
  turn the `tools/probe` flows (normal and `-hostile`) into a reusable
  package and run them in `go test` too, in parallel.

## Performance

The write path was profiled and reworked (see "Done"). Under the stress
benchmark (everyone moving in one area), about half of the remaining CPU
is the system calls that actually send the data.

- **Entity tracking by view distance.** Movement is currently broadcast to
  everyone in the instance: n players moving cost n² packets. Sending
  entity updates only to players whose loaded chunks contain the entity is
  the remaining structural win. It belongs with the entity model below.
- **Cache compressed chunk data.** With compression on, every join and
  chunk-border crossing recompresses the chunks for that player. Measured:
  sending 121 filled chunks costs about 5.8 ms of CPU compressed vs 2.0 ms
  uncompressed. Caching a compressed frame per chunk (invalidated with
  `Chunk.Invalidate`) would save most of the difference. That needs
  per-chunk Chunk Data packets instead of one Map Chunk Bulk per player.
- **Smaller items.** Reuse the read frame buffer per connection (reading
  is under 5% of CPU). `GetPlayerRegistry().GetPlayers()` callers outside
  the library should move to `All()`.

## Minestom-style features

- **Event tree.** Minestom's `EventNode`s let events be scoped per
  instance or player, with filters and child nodes. Today there is one
  global manager. Add per-instance (and per-player) nodes that bubble to
  the global one.
- **Instances.** Instance containers vs shared instances (same chunks,
  separate entities). Pluggable chunk generators
  (`Generator func(unit GenerationUnit)`). Chunk loaders (schematic exists;
  Anvil `.mca` 1.8 region files would be the big one). Saving is opt-in.
- **Entities.** A real entity model: base `Entity` with position,
  velocity, metadata, viewers and auto-viewing by chunk; living entities;
  item entities; movement sync (relative move/teleport packets) on the
  simulation step; simple AI goals. NPCs and holograms would become
  regular entities.
- **Blocks.** Block handlers (custom behaviour per block, placement rules),
  block state helpers for 1.8 data values, and block entities (signs,
  skulls, chests) with NBT.
- **Commands.** Brigadier-style argument parsing (typed arguments,
  sub-commands, permission checks, tab-completion from arguments). 1.8 has
  no command tree packet, so this is server-side only, with completion
  through the tab-complete packet.
- **Inventories.** Typed inventory API (chest, crafting, anvil, and so on),
  click handling with conditions, cursor items, and window property updates.
- **Players.** Skins/textures when online-mode or forwarding provides them,
  boss bar (1.8 uses a wither entity), titles/tab list (partly present),
  sounds and particles helpers.
- **Online mode.** Mojang session authentication with encryption (AES/CFB8,
  `crypto/rsa`), alongside offline and BungeeCord. Velocity's modern
  forwarding doesn't support 1.8, so bungee forwarding stays.

## Project hygiene

- Confirm the GitHub Actions workflow passes. It hasn't been checked since
  the first push, and `gh` isn't installed locally.
- Grow test coverage around packet round-trips and handlers.
- Bump the pinned `staticcheck` and `govulncheck` versions in the
  `Makefile` from time to time. Both run in CI: staticcheck as part of
  `make check`, govulncheck as `make vuln`.
- Tagged releases and a `CHANGELOG.md` once the API settles.

## Done

Kept short; the commit messages have the details.

- **Networking hardening.** Bounded frames with vanilla's size limits,
  decoding from the frame only, panic recovery per connection, a fixed
  login flow (deny, duplicate sessions, handshake states, username
  validation), read/write deadlines, a per-connection send queue, and
  memory-budgeted NBT from clients. `tools/probe -hostile` replays the
  attacks in CI.
- **Write path performance.** Packets are coalesced into one write per
  flush window (`socket.FlushDelay`, 2 ms), broadcasts are encoded once
  (`socket.Prepare`), steady-state writes don't allocate, and burst-sized
  buffers are released. In the stress benchmark (200 players, Docker, 2
  cores), server CPU went from 120% in the Jan 2025 version to 30%,
  delivering all traffic (vs 83%) at similar memory.
- **Connection limits and BungeeGuard.** `max_connections` and
  `max_connections_per_ip` (configurable, checked at accept time), and a
  `bungeeguard` forwarding mode that rejects forwarded logins without a
  valid proxy token, and `trusted_proxies`, which refuses non-proxy
  addresses in proxy modes so they can't use up connection slots. The
  README documents firewalling plain `bungee` mode.
- **World fixes.** World maps are safe for concurrent use; block changes
  invalidate cached chunk data (no more ghost blocks); `Map.Copy` no longer
  shares block palettes with the original; entity IDs are unique under
  concurrency; negative coordinates and out-of-range Y work. The instance
  list and each player's chunk set no longer race fatally.
