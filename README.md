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
| `info_fowarding` | `offline`, `bungee` (BungeeCord IP forwarding) or `bungeeguard` (forwarding protected by a secret token) |
| `bungeeguard_tokens` | tokens accepted in `bungeeguard` mode; list several to rotate them |
| `max_packets_per_second` | packets a client may send per second, averaged over 7 s, before it is disconnected (default 500, `0` = unlimited) |
| `connections_per_second`, `connection_burst` | how fast one IPv4 address or IPv6 /64 may open connections (token bucket; defaults 5/s, burst 10; `0` = unlimited) |
| `logins_per_second`, `login_burst` | the same for login attempts (defaults 0.4/s, burst 3) |
| `trusted_proxies` | proxy IPs or CIDR ranges; exempt from the per-IP limit, and in proxy modes the only addresses allowed to connect |
| `max_connections` | open connections allowed in total (default 1000, `0` = unlimited) |
| `max_connections_per_ip` | open connections allowed from one IPv4 address or IPv6 /64 network (default 8, `0` = unlimited); not applied in proxy modes, where every player has the proxy's IP |

Missing keys get their defaults. A connection over a limit is closed immediately.

### Running behind BungeeCord

In `bungee` mode the server trusts the player name, UUID, IP and skin that
the connecting side forwards. **Anyone who can reach the server's port
directly can therefore join as anyone.** Either firewall the port so only
the proxy can connect, or use `bungeeguard`:

1. Install [BungeeGuard](https://github.com/lucko/BungeeGuard) on the proxy
   (or use Velocity's `bungeeguard` forwarding mode). It adds a secret token
   to the forwarded data.
2. Set `"info_fowarding": "bungeeguard"` and put that token in
   `"bungeeguard_tokens"`.

Logins without a valid token are rejected and logged, and the token is
removed from the player's profile so it never reaches other clients.
Also set `trusted_proxies` to the proxy's address: other addresses are then
refused at connect time, so they can't use up connection slots either.
Without it the server logs a warning at startup.

## Using it

```go
cfg, err := config.Load("config.json") // or config.Default(), config.Parse(...)
if err != nil {
	log.Fatal(err)
}
server, err := sealantern.New(sealantern.Options{Config: cfg})
if err != nil {
	log.Fatal(err)
}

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

ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
defer stop()
if err := server.Start(ctx); err != nil { // returns after a graceful shutdown
	log.Fatal(err)
}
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
