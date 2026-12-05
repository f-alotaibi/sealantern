package sealantern

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand"
	"net"
	"net/netip"
	"os"
	"reflect"
	"runtime/debug"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packethandler"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/pkg/command"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/events"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"

	"github.com/f-alotaibi/sealantern/pkg/event"
)

// Options configure a server for New.
type Options struct {
	// Config is what config.json holds; build it with config.Load,
	// config.Parse or config.Default.
	Config config.Config
	// Conn tunes connections; zero fields take the socket package's
	// defaults. The compression settings come from Config.
	Conn socket.Options
}

type Core struct {
	cfg            *config.Config
	connOpts       socket.Options
	handlers       *packethandler.Registry
	connCounter    int
	brand          string
	playerRegistry *player.PlayerRegistry
	instancesMu    sync.RWMutex // guards instances; added to while running
	instances      map[string]*gameinstance.GameInstance
	commandMgr     *command.Manager
	eventMgr       event.Manager
	limits         connLimiter
	connQuota      quota          // new connections per address
	loginQuota     quota          // login attempts per address
	conns          sync.WaitGroup // connections being served
	connsMu        sync.Mutex
	connSet        map[*socket.Conn]struct{} // open connections, for shutdown
}

// New returns a server for opts. Several servers can run in one process.
func New(opts Options) (*Core, error) {
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	cfg := opts.Config
	c := &Core{
		cfg:            &cfg,
		connOpts:       opts.Conn,
		brand:          "SeaLantern",
		playerRegistry: player.NewPlayerRegistry(),
		instances:      make(map[string]*gameinstance.GameInstance),
		commandMgr:     command.NewManager(),
		eventMgr:       event.New(),
	}
	c.connOpts.CompressionThreshold = cfg.Threshold
	c.connOpts.CompressionLevel = cfg.CompressionLevel
	c.connOpts.LogPackets = cfg.Logs
	c.handlers = packethandler.NewRegistry(c)
	return c, nil
}

// Init reads ./config.json and returns a server for it, panicking if the
// file is missing or invalid. With "logs" set it turns on debug logging
// for the whole process.
//
// Deprecated: use config.Load and New, which return errors.
func Init() *Core {
	cfg, err := config.Load("./config.json")
	if err != nil {
		panic(err)
	}
	if cfg.Logs {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}
	c, err := New(Options{Config: cfg})
	if err != nil {
		panic(err)
	}
	return c
}

// Config returns the server's configuration. Treat it as read-only.
func (c *Core) Config() *config.Config { return c.cfg }

// Start listens on the configured address and serves until ctx is
// cancelled, then shuts down (see Serve). It returns listen errors.
func (c *Core) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", c.cfg.ListenAddress)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", c.cfg.ListenAddress, err)
	}
	return c.Serve(ctx, ln)
}

// shutdownTimeout bounds how long shutdown waits for connections to finish
// after telling them the server is closing.
const shutdownTimeout = 5 * time.Second

// Serve accepts connections on ln until ctx is cancelled. Then it closes
// ln, disconnects every connection with "Server closed", waits up to
// shutdownTimeout for them to finish (closing any that don't), stops the
// background loops and returns nil.
func (c *Core) Serve(ctx context.Context, ln net.Listener) error {
	slog.Info("server launched", "addr", ln.Addr().String())
	if m := c.cfg.InfoFowarding; (m == config.InfoFowardingBungeeMode || m == config.InfoFowardingBungeeGuardMode) && len(c.cfg.TrustedProxies) == 0 {
		slog.Warn("proxy forwarding without trusted_proxies: anyone who can reach the port can use up connection slots; set trusted_proxies or firewall the port")
	}
	var loops sync.WaitGroup
	loops.Go(func() { c.keepAlive(ctx) })
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			slog.Error("failed to accept connection", "err", err)
			time.Sleep(5 * time.Millisecond) // don't spin on persistent errors
			continue
		}
		c.connCounter++
		c.acceptConn(conn, c.connCounter)
	}

	c.shutdown()
	loops.Wait()
	slog.Info("server stopped", "addr", ln.Addr().String())
	return nil
}

// shutdown disconnects every open connection and waits for them to finish.
func (c *Core) shutdown() {
	reason := component.ChatMessage("Server closed")
	for conn := range c.openConns() {
		conn.Disconnect(reason)
	}
	done := make(chan struct{})
	go func() {
		c.conns.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(shutdownTimeout):
		for conn := range c.openConns() {
			conn.Close()
		}
		<-done
	}
	// Instances stop last: quitting players run on their goroutines.
	for _, instance := range c.instanceList() {
		instance.Stop()
	}
}

// openConns returns the connections being served.
func (c *Core) openConns() map[*socket.Conn]struct{} {
	c.connsMu.Lock()
	defer c.connsMu.Unlock()
	return maps.Clone(c.connSet)
}

// acceptConn applies the connection limits, then serves conn. Limits are
// checked here, before any goroutine starts, so a flood of connections
// costs almost nothing once a limit is reached.
func (c *Core) acceptConn(conn net.Conn, id int) {
	cfg := c.cfg
	addr := remoteAddr(conn)
	proxied := cfg.InfoFowarding != config.InfoFowardingOfflineMode && cfg.InfoFowarding != ""
	if proxied && len(cfg.TrustedProxies) > 0 && !cfg.IsTrustedProxy(addr) {
		slog.Debug("refusing connection: not a trusted proxy", "remote", conn.RemoteAddr().String())
		conn.Close()
		return
	}
	perIP := cfg.MaxConnectionsPerIP
	if c.exemptFromAddressLimits(addr) {
		perIP = 0
	} else if !c.connQuota.allow(limitKey(addr), time.Now(), cfg.ConnectionsPerSecond, cfg.ConnectionBurst) {
		slog.Debug("refusing connection: connection rate quota", "remote", conn.RemoteAddr().String())
		conn.Close()
		return
	}
	release, ok := c.limits.acquire(limitKey(addr), cfg.MaxConnections, perIP)
	if !ok {
		slog.Debug("refusing connection: limit reached", "remote", conn.RemoteAddr().String())
		conn.Close()
		return
	}
	sc := socket.NewConnWithOptions(conn, c.connOpts)
	c.connsMu.Lock()
	if c.connSet == nil {
		c.connSet = map[*socket.Conn]struct{}{}
	}
	c.connSet[sc] = struct{}{}
	c.connsMu.Unlock()
	c.conns.Go(func() {
		defer func() {
			c.connsMu.Lock()
			delete(c.connSet, sc)
			c.connsMu.Unlock()
			release()
		}()
		c.handleConnection(sc, id)
	})
}

// connLimiter counts open connections in total and per limitKey.
type connLimiter struct {
	mu    sync.Mutex
	total int
	perIP map[string]int
}

// acquire reserves a slot for a connection from ip; a limit of 0 is
// unlimited. The returned release frees exactly what was reserved.
func (l *connLimiter) acquire(ip string, maxTotal, maxPerIP int) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if maxTotal > 0 && l.total >= maxTotal {
		return nil, false
	}
	if maxPerIP > 0 && l.perIP[ip] >= maxPerIP {
		return nil, false
	}
	if l.perIP == nil {
		l.perIP = map[string]int{}
	}
	l.total++
	l.perIP[ip]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.total--
		if l.perIP[ip]--; l.perIP[ip] == 0 {
			delete(l.perIP, ip)
		}
	}, true
}

func (c *Core) SetBrand(brand string) {
	br := make([]byte, len(brand)+1)
	copy(br[:len(brand)], []byte(brand))
	c.brand = string(br)
}

func (c *Core) Brand() string {
	return c.brand
}

func (c *Core) GetPlayerRegistry() *player.PlayerRegistry {
	return c.playerRegistry
}

func (c *Core) Event() event.Manager {
	return c.eventMgr
}

func (c *Core) Command() *command.Manager {
	return c.commandMgr
}

func (c *Core) keepAlive(ctx context.Context) {
	r := rand.New(rand.NewSource(15768735131534))
	keepalive := &packet.PacketPlayKeepAlive{}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		id := int(r.Int31())
		keepalive.Identifier = id
		for player := range c.playerRegistry.All() {
			if player.Conn.State == types.PLAY {
				player.Conn.ExpectKeepAlive(id)
				player.WritePacket(keepalive)
			}
		}
	}
}

func (c *Core) handleConnection(conn *socket.Conn, id int) {
	defer conn.Close()
	// readLoop recovers its own panics so the cleanup below still runs;
	// this catches a panic in the cleanup itself.
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic while closing connection", "conn", id, "panic", r, "stack", string(debug.Stack()))
		}
	}()

	slog.Info("connected", "remote", conn.RemoteAddr().String(), "conn", id)

	c.readLoop(conn, id)

	// The player is registered during login, so a login that fails after
	// that must be cleaned up too. Only this connection's own entry is
	// removed: a rejected duplicate login shares the UUID of the session
	// that is still online.
	registeredPlayer := c.playerRegistry.GetPlayerFromUUID(conn.UUID)
	if registeredPlayer != nil && registeredPlayer.Conn == conn {
		c.playerRegistry.UnregisterPlayer(registeredPlayer)
		if conn.State == types.PLAY {
			fireQuit := func() {
				c.Event().Fire(&events.PlayerQuitEvent{
					Player: registeredPlayer,
				})
			}
			if owner := registeredPlayer.Owner(); owner != nil {
				owner.Sync(fireQuit)
			} else {
				fireQuit()
			}
			// Each instance removes the player on its own goroutine. This
			// also runs after a join an instance switch has queued, so a
			// player disconnecting mid-switch isn't left behind.
			for _, instance := range c.instanceList() {
				instance.Sync(func() { instance.QuitPlayer(registeredPlayer) })
			}
			if registeredPlayer.Team() != nil {
				registeredPlayer.Team().RemovePlayer(registeredPlayer.Username())
			}
		}
	}
	slog.Info("disconnected", "remote", conn.RemoteAddr().String(), "conn", id)
}

// readLoop reads and handles packets until the connection fails. A panic
// while handling a packet is logged and ends only this connection, so the
// caller's cleanup still runs.
func (c *Core) readLoop(conn *socket.Conn, id int) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic while handling connection", "conn", id, "remote", conn.RemoteAddr().String(), "panic", r, "stack", string(debug.Stack()))
		}
	}()
	for {
		if _, err := c.readPacket(conn); err != nil {
			if !errors.Is(err, io.EOF) {
				slog.Debug("closing connection", "conn", id, "err", err)
			}
			return
		}
	}
}

func (c *Core) GetConfig(config any) {
	file, err := os.ReadFile("./config.json")
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(file, config); err != nil {
		panic(err)
	}
}

// instanceList returns the instances, so callers can iterate without
// holding the lock while instances are added.
func (c *Core) instanceList() []*gameinstance.GameInstance {
	c.instancesMu.RLock()
	defer c.instancesMu.RUnlock()
	return slices.Collect(maps.Values(c.instances))
}

func (c *Core) AddGameInstance(name string, gameinstance *gameinstance.GameInstance) error {
	c.instancesMu.Lock()
	defer c.instancesMu.Unlock()
	if _, ok := c.instances[name]; ok {
		return fmt.Errorf("already has an instance named %s", name)
	}

	c.instances[name] = gameinstance
	gameinstance.Start() // its goroutine runs the chunk tick and its players' packets
	return nil
}

func (c *Core) GetGameInstance(name string) *gameinstance.GameInstance {
	c.instancesMu.RLock()
	defer c.instancesMu.RUnlock()
	if instance, ok := c.instances[name]; ok {
		return instance
	}
	return nil
}

func (c *Core) GetInstanceFromUUID(uuid uuid.UUID) *gameinstance.GameInstance {
	c.instancesMu.RLock()
	defer c.instancesMu.RUnlock()
	for _, instance := range c.instances {
		if instance.HasPlayerFromUUID(uuid) {
			return instance
		}
	}
	return nil
}

func (c *Core) readPacket(conn *socket.Conn) (protocol.PacketIn, error) {
	id, pk, err := conn.ReadPacket()
	if err != nil || !conn.Active() {
		return pk, err
	}
	if !conn.AllowPacket(c.cfg.MaxPacketsPerSecond) {
		slog.Info("disconnecting client: packet rate limit exceeded", "remote", conn.RemoteAddr().String(), "name", conn.Username)
		// Like every disconnect, keep reading (and discarding) until the
		// client closes or the grace period ends, so the message is sent.
		conn.Disconnect(component.ChatMessage("You are sending too many packets"))
		return nil, nil
	}
	if pk == nil {
		return nil, nil
	}
	if _, ok := pk.(*packet.PacketLoginStart); ok {
		addr := remoteAddr(conn)
		if !c.exemptFromAddressLimits(addr) && !c.loginQuota.allow(limitKey(addr), time.Now(),
			c.cfg.LoginsPerSecond, c.cfg.LoginBurst) {
			slog.Info("refusing login: login rate quota", "remote", conn.RemoteAddr().String())
			conn.Disconnect(component.ChatMessage("Too many logins from your address, try again later"))
			return nil, nil
		}
	}
	if c.cfg.Logs && id != 0x03 {
		slog.Debug("packet in", "state", conn.State, "id", id, "type", reflect.TypeOf(pk), "packet", fmt.Sprint(pk))
	}
	// Play-state packets run on the goroutine of the player's instance,
	// which owns the player's and the instance's state. The connection
	// waits for each one (Sync): that keeps at most one task per
	// connection queued, so a client can't outrun a busy instance and grow
	// its queue without bound.
	if conn.State == types.PLAY {
		if p := c.playerRegistry.GetPlayerFromUUID(conn.UUID); p != nil && p.Conn == conn {
			if owner := p.Owner(); owner != nil {
				owner.Sync(func() { c.handlers.Execute(conn, pk, id, c.playerRegistry) })
				return pk, nil
			}
		}
	}
	c.handlers.Execute(conn, pk, id, c.playerRegistry)
	return pk, nil
}

// SwitchToInstance moves p to newInstance: it leaves its current instance
// on that instance's goroutine, then joins newInstance on its goroutine,
// where PlayerSwitchInstanceEvent fires. It returns at once; safe to call
// from any goroutine.
func (c *Core) SwitchToInstance(p *connplayer.ConnectedPlayer, newInstance *gameinstance.GameInstance) {
	if p == nil {
		return
	}
	instance := c.GetInstanceFromUUID(p.UUID())
	if instance == nil || instance == newInstance {
		return
	}
	instance.Execute(func() {
		if !instance.HasPlayerFromUUID(p.UUID()) {
			return
		}
		instance.QuitPlayer(p)
		entries := make([]types.PlayerListEntry, 0)
		for oldInstancePlayers := range instance.Players.All() {
			entries = append(entries, types.PlayerListEntry{
				Profile: *oldInstancePlayers.Profile(),
			})
		}
		p.WritePacket(&packet.PacketPlayPlayerListItem{
			Action:  types.PlayerListActionRemovePlayer,
			Entries: entries,
		})
		if instance.World.Dimension == newInstance.World.Dimension {
			p.WritePacket(&packet.PacketPlayRespawn{
				Dimension:  (instance.World.Dimension + 1) % 2,
				Difficulty: instance.Difficulty,
				Gamemode:   (instance.Gamemode + 1) % 3,
				LevelType:  world.DEFAULT,
			})
		}
		p.WritePacket(&packet.PacketPlayRespawn{
			Dimension:  newInstance.World.Dimension,
			Difficulty: instance.Difficulty,
			Gamemode:   newInstance.Gamemode,
			LevelType:  world.DEFAULT,
		})
		p.SetGamemode(newInstance.Gamemode)
		p.WritePacket(&packet.PacketPlayServerDifficulty{
			Difficulty: newInstance.Difficulty,
		})
		p.LockChunkView()
		p.KnownChunkKeys = make(map[chunk.ChunkKey]bool)
		p.UnlockChunkView()
		newInstance.Execute(func() {
			// The player may have disconnected since the switch started.
			if c.playerRegistry.GetPlayerFromUUID(p.UUID()) != p {
				return
			}
			newInstance.JoinPlayer(p)
			c.Event().Fire(&events.PlayerSwitchInstanceEvent{
				Player:          p,
				CurrentInstance: newInstance,
			})
		})
	})
}

func remoteAddr(conn net.Conn) netip.Addr {
	host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	addr, _ := netip.ParseAddr(host)
	return addr
}

// exemptFromAddressLimits reports whether the per-address limits (per-IP
// connections, connection and login quotas) skip addr: a trusted proxy,
// or anyone in a proxy mode without trusted_proxies, since then every
// player shares the proxy's address.
func (c *Core) exemptFromAddressLimits(addr netip.Addr) bool {
	cfg := c.cfg
	if cfg.IsTrustedProxy(addr) {
		return true
	}
	proxied := cfg.InfoFowarding != config.InfoFowardingOfflineMode && cfg.InfoFowarding != ""
	return proxied && len(cfg.TrustedProxies) == 0
}

// limitKey is what the per-IP limit counts: the exact address for IPv4,
// and the /64 network for IPv6, since one IPv6 user usually controls a
// whole /64 and could otherwise get a fresh budget per address.
func limitKey(addr netip.Addr) string {
	addr = addr.Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}
