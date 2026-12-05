# Roadmap

Direction: a Minestom-style library for 1.8.x (protocol 47) in Go. See
`AGENTS.md` for the principles. Items are roughly in priority order within
each section. Each one should be its own PR with tests.

## Known issues

Fixes need a regression test.

1. **Data races on shared state.** There is no consistent threading model
   yet. World maps have a mutex, and player registries a lock plus a
   snapshot, but other state is still shared freely between connection,
   tick and keepalive goroutines. The proper fix is "Instance ownership"
   below, not scattered mutexes. Two of these can be **fatal runtime
   errors** that `recover` cannot catch. Both come from reading the code
   and have not been reproduced yet:
   - `Core.instances` is ranged over by the tick loop and by every
     connection (`GetInstanceFromUUID`), and written by
     `AddGameInstance`. Adding an instance while the server runs can hit
     "concurrent map iteration and map write".
   - A player's known-chunks map is written by `SendChunksAroundPlayer`
     from both `GameInstance.JoinPlayer` (login goroutine) and
     `GameInstance.Tick` (tick goroutine). The joining player is already
     registered in the instance when its chunks are sent, so the two can
     overlap.
2. **No connection limits.** Each connection's memory is bounded (frames
   ≤ 2 MiB, client NBT ≤ 2 MiB estimated, send queue ≤ 8 MiB), but nothing
   limits how many connections one IP, or everyone together, may open.
   Add per-IP and global limits, plus a cap on connections still in
   handshake or login.
3. **BungeeCord forwarding is trusted from anyone.** With
   `info_fowarding: bungee`, any client that reaches the port can claim any
   UUID, IP and skin. Document that the server must be firewalled so only
   the proxy can connect, and consider an optional shared-secret check.

## Foundations (do these before big features)

- **Server options instead of globals.** `config.LanternConfig` is a global
  read from `./config.json`, and it panics if the file is missing. Packet
  and handler registries are package-level maps, so only one server per
  process is possible. Tunables are package variables or constants
  (`socket.FlushDelay`, `stream.MaxNBTBytes`, timeouts, queue limit).
  Target: `sealantern.New(sealantern.Options{...})`, with config-file
  loading as an optional helper, registries owned by the server, and the
  tunables as options.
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
- `govulncheck` and `staticcheck` in CI once they support the Go version
  in `go.mod`.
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
- **World fixes.** World maps are safe for concurrent use; block changes
  invalidate cached chunk data (no more ghost blocks); `Map.Copy` no longer
  shares block palettes with the original; entity IDs are unique under
  concurrency; negative coordinates and out-of-range Y work.
