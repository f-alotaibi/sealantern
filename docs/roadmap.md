# Roadmap

Direction: a Minestom-style library for 1.8.x (protocol 47) in Go. See
`AGENTS.md` for the principles. Items are roughly in priority order within
each section. Each one should be its own PR with tests.

## Known issues (verified)

These are real bugs in the current code. Fixes need a regression test.

1. **Duplicate entity IDs.** `entitymanager.NextEID` does `Add(1)` then
   `Load()`, so two concurrent callers can get the same ID. Use
   `return eid.Add(1)`.
2. **Data races on shared state.** `Core.instances` is written by
   `AddGameInstance` and read by the tick goroutine and every connection.
   Player registries, world maps and player fields are touched from the
   connection, tick and keepalive goroutines without a consistent locking
   model. Needs a deliberate design (see "Threading model" below), not
   scattered mutexes.

## Foundations (do these before big features)

- **Server options instead of globals.** `config.LanternConfig` is a global
  read from `./config.json`, and it panics if the file is missing. Packet
  and handler registries are package-level maps, so only one server per
  process is possible. Target: `sealantern.New(sealantern.Options{...})`,
  with config-file loading as an optional helper and registries owned by
  the server.
- **Lifecycle.** `Start` blocks forever and calls `os.Exit` on listen
  failure. Target: `Start(ctx) error` / `Shutdown(ctx)`, which closes the
  listener, kicks players with a message and stops the goroutines.
- **Instance ownership (threading model).** Each instance gets one goroutine
  that owns its state: world, players in it, NPCs. Packet handlers and
  other goroutines send it work through a queue instead of changing state
  directly. It handles work **as soon as it arrives**, with no fixed rate
  and no added latency. This fixes the data races (known issue 2) without
  locks in game code. Network I/O stays on the per-connection reader and
  writer goroutines. Document the model in `AGENTS.md` once it lands.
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
- **Integration tests in `go test`.** Once options replace globals, start
  a server on `127.0.0.1:0` inside a test and drive it with the
  `tools/probe` logic as a reusable package.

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
  simulation step; simple AI goals. NPCs and holograms would become regular entities.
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
- **Compression and performance.** Pool writers and zlib encoders, cache
  encoded chunk packets per chunk version, and benchmark with
  `testing.B` plus allocation reports.

## Project hygiene

- Grow test coverage around `stream`, packet round-trips and handlers.
- `govulncheck` and `staticcheck` in CI once they support the Go version
  in `go.mod`.
- Tagged releases and a `CHANGELOG.md` once the API settles.
