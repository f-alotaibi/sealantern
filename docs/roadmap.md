# Roadmap

Direction: a Minestom-style library for 1.8.x (protocol 47) in Go. See
`AGENTS.md` for the principles. Items are roughly in priority order within
each section. Each one should be its own PR with tests.

## Known issues (verified)

These are real bugs in the current code. Fixes need a regression test.

1. **A panic in any handler kills the server.** `Core.handleConnection`
   (`sealantern/sealantern.go`) has no `recover`. Add one per connection
   that logs and disconnects only that player.
2. **Short reads on compressed packets.** `readPacketWithCompression` uses
   `conn.Reader.Read(compressed)` and `r.Read(uncompressed)`, which can
   return fewer bytes than asked. It should use `io.ReadFull`, check that
   the decompressed size equals `dataLength`, and bound `dataLength`, since
   a client can claim a huge size and force a large allocation.
3. **Duplicate entity IDs.** `entitymanager.NextEID` does `Add(1)` then
   `Load()`, so two concurrent callers can get the same ID. Use
   `return eid.Add(1)`.
4. **Data races on shared state.** `Core.instances` is written by
   `AddGameInstance` and read by the tick goroutine and every connection.
   Player registries, world maps and player fields are touched from the
   connection, tick and keepalive goroutines without a consistent locking
   model. Needs a deliberate design (see "Threading model" below), not
   scattered mutexes.
5. **Leftover debug print.** `LoginStartHandler` (`handlers/handlers.go`)
   calls `println(p.Protocol)` on a version mismatch. Use `slog`.
6. **BungeeCord UUID parse errors are ignored.** In bungee mode,
   `uuid.Parse(proxyData[2])` errors are dropped and the player gets a nil
   UUID. They should be disconnected instead.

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
- **Real tick loop.** The "tick" runs every 500 ms and only streams
  chunks. Target: a fixed 20 TPS loop per instance with a scheduler API
  (run later, repeat every N ticks), which is what Minestom's
  `SchedulerManager` provides.
- **Threading model.** Pick one and document it in `AGENTS.md`. Options:
  each instance's state is owned by its tick goroutine and connections
  enqueue work onto it (Minestom-like, no locks in user code), or
  per-object locking. The first fits a tick-based game server better.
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
  item entities; per-tick movement sync (relative move/teleport packets);
  simple AI goals. NPCs and holograms would become regular entities.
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
