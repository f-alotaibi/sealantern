# AGENTS.md

Instructions for coding agents working on SeaLantern. Read this before
changing code. `README.md` is the user-facing overview; `docs/roadmap.md`
holds direction and known issues.

## What this project is

SeaLantern is a **Go library for writing Minecraft 1.8.x servers**
(Java Edition, protocol version **47** only). The goal is to be for 1.8
in Go what [Minestom](https://minestom.net) is for modern versions in Java:

- **A library, not a server.** Users write their own `main`, build worlds,
  subscribe to events and register commands. There is no `main` package in
  the library itself; `examples/basic` is the reference program.
- **No vanilla behaviour by default.** Nothing happens (chat broadcast,
  block physics, mob AI, saving) unless the user's code or an explicit
  opt-in API does it. Prefer exposing an event or a hook over hardcoding
  game logic.
- **Instances, not worlds-on-disk.** Players live in `GameInstance`s, each
  with an in-memory `map_world.Map`. Worlds are built in code or loaded from
  `.schematic` files.
- **Lightweight.** Low memory per player and chunk, no reflection-heavy
  frameworks, no third-party dependencies.
- **1.8 only.** Do not add multi-version support, ViaVersion-style
  translation, or post-1.8 features (offhand, 1.9 combat, and so on) unless
  the maintainer asks for it.

The project predates coding agents and was forked from typhooncore, so a lot
of code is older and rougher than the conventions below. Follow the
conventions in new code. Don't mass-rewrite old code unless that's the task.

## Commands

```sh
make check   # gofmt check, go vet, go fix -diff, staticcheck, go test -race: CI runs this
make vuln    # govulncheck (needs network); CI runs it on every push
make smoke   # run examples/basic (compression off, then on) against tools/probe, normal and -hostile
make run     # run the example server on :25565 (reads ./config.json)
make fmt     # gofmt -w .
go test ./pkg/nbt -run TestRoundTrip   # a single test
```

Before you say a change is done, `make check` must pass. Run `make smoke`
too for any change to the protocol, login/join flow, packets, worlds or
chunks. Unit tests alone won't catch a client that fails to join.
`internal/probe` is a headless 1.8 client that follows Set Compression;
`sealantern.TestProbe` runs it against in-process servers (compression
off and on) on every `make check`, and `tools/probe` runs it against a
real binary for `make smoke`. Its
`-hostile` mode replays known attacks (bad lengths, oversized frames,
handshake into play, bad usernames, short plugin messages), requires each
offending connection to be closed, and then checks the server still
works. Extend the normal flow when you add flows worth smoke-testing. When
you fix a new way a client can break the server, add the attack to
`-hostile`.

There is no real Minecraft client in the loop. If a change can only be
verified in-game (rendering, client-side behaviour), say so explicitly
instead of claiming it works.

## Go version and dependencies

- Go **1.27** (`go.mod`). Use modern Go: generics, `range` over ints and
  functions, `min`/`max`, `slices`/`maps`, `reflect.TypeFor`, `any`.
  `make check` runs `go fix -diff` and fails on code that could be
  modernized. Apply it with `go fix ./...`.
- **Zero third-party dependencies.** `go.mod` has no `require` block. Ask
  before adding one; prefer the standard library or a small in-tree package.
  - UUIDs: the standard library package `uuid` (`import "uuid"`, Go 1.27+),
    not `github.com/google/uuid`. `uuid.Nil()` is a function, there is no
    `FromBytes` (copy into the `[16]byte`), use `uuid.NewV4()` for random.
  - Logging: `log/slog` with key/value attributes:
    `slog.Info("connected", "remote", addr, "conn", id)`. Packet traces use
    `slog.Debug`; the `logs` config flag turns on debug level. Don't use
    `log` or `fmt.Println`/`println` for diagnostics.
  - NBT: in-tree `pkg/nbt`, written from the spec. The old `seebs/nbt` has
    no license and must not be copied from.
  - Events: in-tree `pkg/event`, an MIT-licensed copy of
    `robinbraemer/event` ported to slog. Keep `pkg/event/LICENSE`.

## Layout

```
sealantern/            Core: New(Options), Start(ctx)/Serve(ctx, ln), shutdown, limits, instances, keepalive, tick
  server/              Server interface handed to packet handlers (avoids import cycles)
  entitymanager/       Global entity ID allocator
config/                Config: config.json schema, Load/Parse/Default, validation (no globals)
minecraft/
  protocol/            PacketIn / PacketOut interfaces
    stream/            ProtocolReader / ProtocolWriter: VarInt, strings, positions, slots, NBT, metadata
    packet/            Packet structs and the packet ID registry
      s_packets.go     Serverbound packets (client -> server): Read()
      c_packets.go     Clientbound packets (server -> client): Write()
      packet_registry.go  Packet IDs for both directions
      handlers/        Handlers for serverbound packets (game logic lives here)
    packethandler/     Maps (state, packet ID) to a handler
  player/              Player registry, ConnectedPlayer, IPlayer, socket.Conn, profiles, inventory
  world/               Positions, dimensions; chunk/ (sections, palette); map_world/ (Map = an instance's world); metadata/
  entity/ blocks/ types/   Entity interfaces, blocks, protocol enums
pkg/                   Public, mostly self-contained building blocks:
  event/ events/       Event manager (generic) / the server's event types
  gameinstance/        GameInstance: a world plus its players and NPCs
  command/             Command manager and SimpleCommand
  nbt/ component/ chat/  NBT, chat components, colours
  npc/ hologram/ scoreboard/ gui/ inventory/ slot/ material/ itemutil/ rayutil/ schematic/ permission/ uuidutil/
examples/basic/        Reference server built on the library
internal/probe/        Headless protocol-47 client (normal and hostile flows) used by tests
tools/probe/           Command-line wrapper around internal/probe for smoke tests
scripts/smoke.sh       Used by `make smoke` and CI
```

## How it works

**Servers and config.** There is no global state: `sealantern.New(Options{Config, Conn})`
builds a server from a `config.Config` (from `config.Load`, `Parse` or
`Default`) and optional `socket.Options`, and several servers can run in
one process. Packet handlers reach the config through `server.Server.Config()`,
and connections get their settings as `socket.Options`. Don't add package-level
mutable state; put it on the server or the connection. The packet ID
registry is a fixed protocol table built at package load.

**Server lifecycle.** `Start(ctx)` listens on the configured address and
calls `Serve(ctx, ln)`, which returns when `ctx` is cancelled. On shutdown
it closes the listener, disconnects every connection with "Server closed",
waits up to 5 s for them, and stops the keepalive and tick loops. Nothing
calls `os.Exit`. Tests serve on a `127.0.0.1:0` listener.

**Connection lifecycle.** `Core.Serve` accepts TCP connections. Then
`acceptConn` applies `max_connections`, `max_connections_per_ip` and
`trusted_proxies` (closing excess or untrusted connections at once) and runs `handleConnection` in a
goroutine per connection. It loops
`Conn.ReadPacket`, which reads one whole frame with `stream.ReadFrame`.
That function enforces vanilla's size limits and decompresses the frame
after Set Compression. `ReadPacket` then looks up the packet type by
`(state, id)` in `packet_registry.go` and decodes it with `Read` **from that
frame only**, so a decoder can't desynchronise the stream. The result is
dispatched through `packethandler.ExecutePacketHandler`. A panic while
handling a packet is recovered in `readLoop` and drops only that
connection.
Handshake, Status and Login handlers get the `*socket.Conn`. Play handlers
get the `*connplayer.ConnectedPlayer`, looked up by the connection's UUID.

**Login and join.** The handshake accepts only next state 1 (status) or 2
(login), and anything else closes the connection. `LoginStartHandler`
checks the protocol version (47) and the username (1–16 of
`[A-Za-z0-9_]`). It then assigns the UUID: an offline UUID, or the
BungeeCord-forwarded one when `info_fowarding` is `bungee` or
`bungeeguard`. In `bungeeguard` mode the forwarded properties must hold
exactly one valid `bungeeguard-token`, which is then stripped. Next it fires
`PlayerPreLoginEvent`, and a deny disconnects the client and stops the login.
If the same UUID is already online, it kicks that session and waits for it
to be cleaned up, as vanilla does. Only then does it send Set Compression
and Login Success, and fire `PlayerPreJoinEvent`. A subscriber **must**
call `SetInstance` on the pre-join event or the player is kicked. It then fires `PermissionSetupEvent` and sends Join Game. Next it
fires `PlayerJoinEvent` and calls `GameInstance.JoinPlayer`, which teleports
the player, sends chunks and spawns visible players.

**Disconnecting.** `Conn.Disconnect` sends the disconnect packet for the
current state and half-closes the socket. The read loop then discards
anything the client still sends, waits up to a second for it to close, and
runs the quit cleanup. After `Disconnect`, handlers no longer run for that
connection.

**Sending packets.** Build a clientbound struct and call
`player.WritePacket(&packet.PacketPlayX{...})` (or `conn.WritePacket`). The
ID comes from the type via `clientBoundPackets`; an unregistered type is
silently dropped (ID -1). `WritePacket` encodes the packet in the calling
goroutine, so it returns encoding errors and you may reuse the struct
afterwards. It then appends the frame to the connection's pending
buffer; it never blocks on the network and is safe from any goroutine.
Each connection has a writer goroutine that collects packets for
`socket.Options.FlushDelay` (2 ms by default) and sends them in one write, with a
30s write deadline. A client more than 8 MiB behind is dropped, so one
slow client can't stall others. Reads have a 30s deadline, as in vanilla.
**When sending the same packet to many players, encode it once with
`socket.Prepare` and send it with `WritePrepared`** (see
`GameInstance.MovePlayer`). Per-recipient `WritePacket` in a broadcast
loop re-encodes, and re-compresses, the packet for every player.

**Events.** `server.Event()` is a `pkg/event` manager. Subscribe with the
generic helper `event.Subscribe(server.Event(), priority, func(e *events.X) {...})`.
Higher priority runs first. Events are plain pointer structs in
`pkg/events`. Cancellable ones expose `SetAllowed(bool)`, `Deny`, or
similar. Handlers fire events and then check the result fields.
Subscriber panics are recovered and logged.

**Worlds.** `map_world.Map` holds chunks keyed by `chunk.ChunkKey`. A chunk
has 16 lazily-allocated sections with a palette. Block IDs are 1.8 "full
IDs": `id<<4 | data`. Chunk wire data is cached, so call `chunk.Reload` after
bulk edits (see `examples/basic`). Block to chunk is always `x >> 4` and
in-chunk is `x & 15`, never `/ 16` or `% 16`, which are wrong for negatives.
Valid Y is `map_world.MinY..MaxY` (0..255).

**Threading model: instances own their state.** Each `GameInstance` has
one goroutine (`pkg/gameinstance/executor.go`) that owns the instance's
world, its players' game state and its NPCs. The server runs these on it:
play-state packet handlers, `JoinPlayer`/`QuitPlayer` with the join and
quit events, the 500 ms chunk tick, and `SwitchToInstance`. Event
subscribers fired from those run there too, so they can touch instance and
player state freely. Rules:

- Code on any other goroutine (your timers, another instance, `main`) must
  use `instance.Execute(fn)` (async) or `instance.Sync(fn)` (waits). Never
  call `Sync` from the instance's own goroutine; it would wait for itself.
- For delays and repeats use `instance.RunAfter(d, fn)` and
  `RepeatEvery(d, fn)`, which run `fn` on the instance's goroutine. Don't
  start goroutines that sleep and then touch game state.
- Durations are timestamps, not counters: there is no fixed game tick (see
  the bow charge in the block placement handler).
- A player's owner is its instance (`p.Owner()`); it is set by
  `JoinPlayer` and cleared by `QuitPlayer`.
- Network I/O stays off the instance goroutine: each connection has a
  reader goroutine (decodes, rate-limits, then hands play packets to the
  instance) and a writer goroutine. `WritePacket` never blocks. The
  keepalive loop only touches connections.

A few interim locks from before this model remain (world map, chunk view,
position, registries); they are harmless and can go once nothing outside
an instance goroutine needs them. Run `go test -race` when touching any of
this.

## Conventions

- **Treat all client input as hostile.** Packets come from untrusted
  clients. Never index, allocate or loop based on a client-supplied
  length or coordinate without bounds checks. Frames are capped
  (`stream.MaxPacketLength`, `MaxDataLength`, `MaxStringBytes`), but a
  decoder must still check any count it reads before allocating or looping
  on it. Cap what input *expands into*, not just its size on the wire:
  client NBT goes through `nbt.ReadLimited` with `stream.MaxNBTBytes`. A panic only drops the one connection, but it is still a bug. See
  `pkg/nbt/read.go`, `stream.ReadFrame` and `Map.GetBlock` for the
  expected style.
- **Packets** follow the existing shape: a struct with exported fields,
  `Read(r *stream.ProtocolReader, length int) error` and/or
  `Write(w *stream.ProtocolWriter) error`, fields in wire order, returning
  the first error. In `Read`, `length` is the number of packet data bytes
  (excluding the packet ID). Use `stream.VarIntSize` when a "rest of packet"
  field has to subtract earlier fields. Name them after the protocol page:
  `PacketPlay<Name>`, `PacketLogin<Name>`, `PacketStatus<Name>`. Where a
  name exists in both directions the clientbound one gets a `Client` suffix
  (`PacketPlayPlayerPositionAndLookClient`). Register IDs in
  `packet_registry.go` and cite the protocol page section in a comment for
  anything non-obvious. To add a packet, follow
  `.claude/skills/add-packet/SKILL.md`; the steps apply to any agent.
- **Wire types.** VarInt is a 32-bit value in at most 5 bytes
  (`ReadVarInt`/`WriteVarInt` handle negatives). Positions are packed
  26/12/26-bit signed. Entity positions in many 1.8 packets are fixed-point
  ×32 (`Position.IntX()`), and angles are 1/256 of a turn (`IntYaw()`).
  Strings are VarInt-length-prefixed UTF-8. Chat is JSON (`pkg/component`).
- **Errors** are returned, not panicked, from anything reachable from
  network input. Wrap with context when it helps:
  `fmt.Errorf("read slot: %w", err)`.
- **Tests** use the standard `testing` package (no testify): table-driven,
  in the package under test (`package x`, `x_test.go`). Use spec test
  vectors where they exist (see `stream_test.go` and `nbt_test.go`). New
  wire encoding needs a round-trip test. Bug fixes need a regression test.
- **Public API.** `pkg/` and the exported parts of `minecraft/` and
  `sealantern/` are what library users import. Avoid breaking renames
  unless the task is an API redesign. When you add API, add or extend an
  example.
- **Formatting and style:** `gofmt`, standard Go naming for new code
  (`ID`, `UUID`, `NewX`). Older code has `GetX`/`Getid`-style names; leave
  them unless you're refactoring that area.
- **Comments** explain *why* or cite the protocol, not what the next line
  does.

## Protocol references

- Packet spec for 1.8.9 / protocol 47 (archived wiki.vg revision):
  https://minecraft.wiki/w/Protocol?oldid=2772100
- Protocol version numbers: https://minecraft.wiki/w/Minecraft_Wiki:Projects/wiki.vg_merge/Protocol_version_numbers
- NBT format: https://minecraft.wiki/w/NBT_format
- wiki.vg itself is gone; old `wiki.vg/...` links no longer resolve.

Current minecraft.wiki pages (Chunk format, Entity metadata, and others)
describe **modern** versions. Check that a page is the 1.8 revision before
using it. The 1.8 entity metadata format is in the 1.8.9 packet page above.

## Git

- Branch from `main`. Keep commits focused: one logical change each, and
  formatting-only changes in their own commit. Write a short imperative
  subject, and a body explaining why for anything non-obvious.
- Every commit should pass `make check`.
- Don't commit `config.json` changes that are only for local testing.
