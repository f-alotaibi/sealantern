package sealantern

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"net"
	"os"
	"reflect"
	"time"
	"uuid"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packethandler"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/pkg/command"
	"github.com/f-alotaibi/sealantern/pkg/events"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"

	"github.com/f-alotaibi/sealantern/pkg/event"
)

type Core struct {
	connCounter    int
	brand          string
	playerRegistry *player.PlayerRegistry
	instances      map[string]*gameinstance.GameInstance
	commandMgr     *command.Manager
	eventMgr       event.Manager
}

func Init() *Core {
	config.InitConfig()
	if config.LanternConfig.Logs {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}
	c := &Core{
		connCounter:    0,
		brand:          "SeaLantern",
		playerRegistry: player.NewPlayerRegistry(),
		instances:      make(map[string]*gameinstance.GameInstance),
		commandMgr:     command.NewManager(),
		eventMgr:       event.New(),
	}
	packethandler.InitRegistry(c)
	packet.InitRegistry()
	return c
}

func (c *Core) Start() {
	ln, err := net.Listen("tcp", config.LanternConfig.ListenAddress)
	if err != nil {
		slog.Error("failed to listen", "addr", config.LanternConfig.ListenAddress, "err", err)
		os.Exit(1)
	}
	slog.Info("server launched", "addr", config.LanternConfig.ListenAddress)
	go c.keepAlive()
	go c.tick()
	for {
		conn, err := ln.Accept()
		if err != nil {
			slog.Error("failed to accept connection", "err", err)
		} else {
			c.connCounter += 1
			socketConn := socket.NewConn(conn)
			go c.handleConnection(socketConn, c.connCounter)
		}
	}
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

// "tick" is a wrong term, but whatever.
// basically tells all instances to "tick", which basically load all chunks for players, for now
func (c *Core) tick() {
	for {
		for _, instance := range c.instances {
			instance.Tick()
		}
		time.Sleep(500 * time.Millisecond) // 2 ticks / s
	}
}

func (c *Core) keepAlive() {
	r := rand.New(rand.NewSource(15768735131534))
	keepalive := &packet.PacketPlayKeepAlive{}
	for {
		id := int(r.Int31())
		keepalive.Identifier = id
		for _, player := range c.playerRegistry.GetPlayers() {
			if player.Conn.State == types.PLAY {
				player.Conn.KeepAlive = id
				player.WritePacket(keepalive)
			}
		}
		time.Sleep(5 * time.Second)
	}
}

func (c *Core) handleConnection(conn *socket.Conn, id int) {
	defer conn.Close()

	slog.Info("connected", "remote", conn.RemoteAddr().String(), "conn", id)

	for {
		var err error
		_, err = c.readPacket(conn)
		if err != nil {
			break
		}
	}

	if conn.State == types.PLAY {
		registeredPlayer := c.playerRegistry.GetPlayerFromUUID(conn.UUID)
		if registeredPlayer != nil {
			c.playerRegistry.UnregisterPlayer(registeredPlayer)
			c.Event().Fire(&events.PlayerQuitEvent{
				Player: registeredPlayer,
			})
			for _, instance := range c.instances {
				instance.QuitPlayer(registeredPlayer)
			}
			if registeredPlayer.Team() != nil {
				registeredPlayer.Team().RemovePlayer(registeredPlayer.Username())
			}
		}
	}
	conn.Disconnected = true
	slog.Info("disconnected", "remote", conn.RemoteAddr().String(), "conn", id)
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

func (c *Core) AddGameInstance(name string, gameinstance *gameinstance.GameInstance) error {
	if _, ok := c.instances[name]; ok {
		return fmt.Errorf("already has an instance named %s", name)
	}

	c.instances[name] = gameinstance
	return nil
}

func (c *Core) GetGameInstance(name string) *gameinstance.GameInstance {
	if instance, ok := c.instances[name]; ok {
		return instance
	}
	return nil
}

func (c *Core) GetInstanceFromUUID(uuid uuid.UUID) *gameinstance.GameInstance {
	for _, instance := range c.instances {
		if instance.HasPlayerFromUUID(uuid) {
			return instance
		}
	}
	return nil
}

func (c *Core) readPacket(conn *socket.Conn) (packet protocol.PacketIn, err error) {
	if conn.Compression {
		return c.readPacketWithCompression(conn)
	}
	return c.readPacketWithoutCompression(conn)
}

func (c *Core) readPacketWithoutCompression(conn *socket.Conn) (packet protocol.PacketIn, err error) {
	length, err := conn.Reader.ReadVarInt()
	if err != nil {
		return
	}

	id, err := conn.Reader.ReadVarInt()
	if err != nil {
		return
	}
	packet, err = conn.HandlePacket(id, length, conn.Reader)
	if err != nil {
		return
	} else if packet != nil {
		if config.LanternConfig.Logs {
			if id != 0x03 {
				slog.Debug("packet in", "id", id, "type", reflect.TypeOf(packet), "packet", fmt.Sprint(packet))
			}
		}
		packethandler.ExecutePacketHandler(conn, packet, id, c.playerRegistry)
	}
	return
}

func (c *Core) readPacketWithCompression(conn *socket.Conn) (packet protocol.PacketIn, err error) {
	packetLength, err := conn.Reader.ReadVarInt()
	if err != nil {
		return
	}

	dataLength, err := conn.Reader.ReadVarInt()
	if err != nil {
		return
	}
	dataLengthLength := binary.PutUvarint(conn.Reader.Buffer[:], uint64(dataLength))
	length := packetLength - dataLengthLength
	var id int
	if dataLength == 0 {
		id, err = conn.Reader.ReadVarInt()
		if err != nil {
			return
		}
		packet, err = conn.HandlePacket(id, length, conn.Reader)
		if err != nil {
			return nil, err
		}
	} else {
		var compressed []byte = make([]byte, length)
		conn.Reader.Read(compressed)
		var uncompressed []byte = make([]byte, dataLength)
		r, err := zlib.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return nil, err
		}
		r.Read(uncompressed)
		r.Close()
		uncompressedReader := &stream.ProtocolReader{
			Reader: bufio.NewReader(bytes.NewBuffer(uncompressed)),
		}

		id, err = uncompressedReader.ReadVarInt()
		if err != nil {
			return nil, err
		}
		packet, err = conn.HandlePacket(id, len(uncompressed), uncompressedReader) // length is not mentioned compressed data
		if err != nil {
			return nil, err
		}
	}

	if packet != nil {
		if config.LanternConfig.Logs {
			if id != 0x03 {
				slog.Debug("packet in (uncompressed)", "state", conn.State, "id", id, "type", reflect.TypeOf(packet), "packet", fmt.Sprint(packet))
			}
		}
		packethandler.ExecutePacketHandler(conn, packet, id, c.playerRegistry)
	}
	return
}

func (c *Core) SwitchToInstance(p *connplayer.ConnectedPlayer, newInstance *gameinstance.GameInstance) {
	if p == nil {
		return
	}
	instance := c.GetInstanceFromUUID(p.UUID())
	if instance == newInstance {
		return
	}
	if !instance.HasPlayerFromUUID(p.UUID()) {
		return
	}
	instance.QuitPlayer(p)
	entries := make([]types.PlayerListEntry, 0)
	for _, oldInstancePlayers := range instance.Players.GetPlayers() {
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
	p.KnownChunkKeys = make(map[chunk.ChunkKey]bool)
	newInstance.JoinPlayer(p)
	c.Event().Fire(&events.PlayerSwitchInstanceEvent{
		Player:          p,
		CurrentInstance: newInstance,
	})
}
