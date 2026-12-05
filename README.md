# SeaLantern

A Go library for building **Minecraft 1.8.x** servers (Java Edition,
protocol 47). It aims to be for 1.8 what [Minestom](https://minestom.net)
is for modern versions: you write the server in code, and nothing vanilla
happens unless you ask for it.

It started as a fork of typhooncore with everything beyond 1.8 removed.
Today it suits lobbies, limbo servers and minigames behind a BungeeCord
proxy, where a full Spigot server is overkill.

> **Status:** early and evolving. The API will change. See
> [`docs/roadmap.md`](docs/roadmap.md) for known issues and direction.

## Features

- Login (offline mode and BungeeCord IP forwarding), status ping, optional
  compression
- Game instances with in-memory worlds, built in code or loaded from
  `.schematic` files
- Event system with priorities (join, chat, move, damage, block break,
  inventory clicks, and more)
- Commands with tab completion
- Scoreboards and teams, titles, tab list header/footer, action bar
- NPCs, holograms, GUIs and inventories
- Basic PvP elements (damage, blocking, bows)
- No third-party dependencies

## Quick start

Requires Go 1.27+.

```sh
git clone https://github.com/f-alotaibi/sealantern
cd sealantern
make run          # starts examples/basic on :25565
```

Connect with a 1.8.x client to `localhost`. Settings are read from
`./config.json`:

| key | meaning |
| --- | --- |
| `listen_address` | address to bind, e.g. `:25565` |
| `logs` | enable debug logging, including packet traces |
| `enable_compression`, `compression_threshold`, `compression_level` | protocol compression |
| `info_fowarding` | `offline` or `bungee` (BungeeCord IP forwarding) |

## Using it

```go
server := sealantern.Init()

lobby := &gameinstance.GameInstance{
	World:    myWorld, // *map_world.Map
	Gamemode: types.ADVENTURE,
	Players:  player.NewPlayerRegistry(),
}
server.AddGameInstance("lobby", lobby)

event.Subscribe(server.Event(), 0, func(e *events.PlayerPreJoinEvent) {
	e.SetInstance(lobby) // required, or the player is kicked
})

event.Subscribe(server.Event(), 0, func(e *events.PlayerChatEvent) {
	// chat is not broadcast unless you do it
})

server.Start()
```

[`examples/basic`](examples/basic/main.go) is a complete, runnable version.

## Development

```sh
make check   # gofmt, go vet, go fix -diff, go test -race (what CI runs)
make smoke   # start the example server and log in with a headless client, then replay attacks
```

`tools/probe` is a minimal protocol-47 client used by `make smoke`. Useful
references are the [1.8.9 protocol spec](https://minecraft.wiki/w/Protocol?oldid=2772100)
and the [NBT format](https://minecraft.wiki/w/NBT_format).

Contributors, human or AI, should read [`AGENTS.md`](AGENTS.md) for the
architecture, conventions and the rules for handling untrusted client input.

## License

See [LICENSE](LICENSE). `pkg/event` is derived from
[robinbraemer/event](https://github.com/robinbraemer/event) (MIT; see
`pkg/event/LICENSE`).
