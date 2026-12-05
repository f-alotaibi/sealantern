package socket

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"fmt"
	"log/slog"
	"net"
	"reflect"
	"sync"
	"time"
	"uuid"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/pkg/component"
)

type Conn struct {
	net.Conn
	Reader       *stream.ProtocolReader
	Username     string
	UUID         uuid.UUID
	Compression  bool
	KeepAlive    int
	PacketsQueue chan protocol.PacketOut

	ProxyData   []string
	packetMutex sync.Mutex

	// frame and frameReader decode the current packet; reused across packets.
	frame       bytes.Reader
	frameReader *stream.ProtocolReader

	State        types.State
	Protocol     int32
	Disconnected bool
}

func NewConn(conn net.Conn) *Conn {
	return &Conn{
		Conn: conn,
		Reader: &stream.ProtocolReader{
			Reader: bufio.NewReader(conn),
		},
		Compression:  false,
		KeepAlive:    0,
		State:        types.HANDSHAKING,
		Disconnected: false,
	}
}

func (c *Conn) WritePacket(packetOut protocol.PacketOut) (err error) {
	if c.Disconnected {
		return
	}
	id := packet.GetPacketIDFromClientPacket(reflect.TypeOf(packetOut).Elem())
	if id == -1 {
		return
	}
	c.packetMutex.Lock()
	defer c.packetMutex.Unlock()
	return c.writePacket(packetOut, id)
}

func (c *Conn) writePacket(packet protocol.PacketOut, id int16) (err error) {
	if c.Compression {
		return c.writePacketWithCompression(packet, id)
	}
	return c.writePacketWithoutCompression(packet, id)
}

/*
Without compression
Field Name 		Field Type 		Notes
Length 			VarInt 			Length of packet data + length of the packet ID
Packet ID 		VarInt
Data 			Byte Array 		Depends on the connection state and packet ID, see the sections below
*/
func (c *Conn) writePacketWithoutCompression(packet protocol.PacketOut, id int16) (err error) {
	packetWriter := &stream.ProtocolWriter{}
	packetWriter.WriteVarInt(int(id)) // Packet ID
	packet.Write(packetWriter)        // Data

	packetData := packetWriter.Bytes() // Packet ID + Data Uncompressed

	writer := &stream.ProtocolWriter{}
	writer.WriteVarInt(len(packetData)) // Length
	writer.WriteByteArray(packetData)

	c.Conn.Write(writer.Bytes())

	if config.LanternConfig.Logs {
		if id != 0x26 {
			slog.Debug("packet out", "id", id, "type", reflect.TypeOf(packet), "packet", fmt.Sprint(packet))
		}
	}
	return nil
}

/*
With Compression
Compressed? 	Field Name 		Field Type 		Notes
No 				Packet Length 	VarInt 			Length of Data Length + compressed length of (Packet ID + Data)
No 				Data Length 	VarInt 			Length of uncompressed (Packet ID + Data) or 0
Yes 			Packet ID 		Varint 			zlib compressed packet ID (see the sections below)
|__				Data 			Byte Array 		zlib compressed packet data (see the sections below)
*/

func (c *Conn) writePacketWithCompression(packet protocol.PacketOut, id int16) (err error) {
	packetWriter := &stream.ProtocolWriter{}
	packetWriter.WriteVarInt(int(id))
	packet.Write(packetWriter)

	packetData := packetWriter.Bytes()

	dataWriter := &stream.ProtocolWriter{}
	if len(packetData) < config.LanternConfig.Threshold {
		dataWriter.WriteVarInt(0) // Data Length
		dataWriter.Write(packetData)
	} else {
		var b bytes.Buffer
		var encoder *zlib.Writer
		if config.LanternConfig.CompressionLevel > 9 || config.LanternConfig.CompressionLevel < -1 {
			encoder, _ = zlib.NewWriterLevel(&b, -1)
		} else {
			encoder, _ = zlib.NewWriterLevel(&b, config.LanternConfig.CompressionLevel)
		}
		encoder.Write(packetData)
		encoder.Close()
		dataWriter.WriteVarInt(len(packetData))
		dataWriter.Write(b.Bytes())
	}

	writer := &stream.ProtocolWriter{}
	writer.WriteVarInt(dataWriter.Len())
	writer.Write(dataWriter.Bytes())
	c.Conn.Write(writer.Bytes())

	if config.LanternConfig.Logs {
		if id != 0x26 {
			slog.Debug("packet out", "id", id, "type", reflect.TypeOf(packet), "packet", fmt.Sprint(packet))
		}
	}
	return nil
}

// ReadPacket reads the next packet frame and decodes it. Decoding reads
// only from that frame, so a decoder that reads too little or too much
// cannot desynchronise the stream. pk is nil for packets the server does
// not know; they are skipped.
func (c *Conn) ReadPacket() (id int, pk protocol.PacketIn, err error) {
	body, err := stream.ReadFrame(c.Reader, c.Compression, config.LanternConfig.Threshold)
	if err != nil {
		return 0, nil, err
	}
	c.frame.Reset(body)
	if id, err = stream.DecodeVarInt(&c.frame); err != nil {
		return 0, nil, err
	}
	length := c.frame.Len()
	if c.frameReader == nil {
		c.frameReader = &stream.ProtocolReader{Reader: bufio.NewReaderSize(&c.frame, 16)}
	} else {
		c.frameReader.Reset(&c.frame)
	}
	pk, err = c.HandlePacket(id, length, c.frameReader)
	return id, pk, err
}

// HandlePacket decodes packet id from reader, which holds length bytes of
// packet data. It returns nil for packets unknown in the current state.
func (c *Conn) HandlePacket(id int, length int, reader *stream.ProtocolReader) (handledPacket protocol.PacketIn, err error) {
	typ := packet.GetPacketTypeFromRegistry(c.State, id)

	if typ == nil {
		if config.LanternConfig.Logs {
			slog.Debug("unknown packet", "state", c.State, "id", id)
		}
		return nil, nil
	}

	handledPacket, _ = reflect.New(typ).Interface().(protocol.PacketIn)

	if err = handledPacket.Read(reader, length); err != nil {
		return nil, err
	}
	return
}

// Disconnect sends message with the disconnect packet for the current
// state (none before login) and closes the connection. Packets the client
// sends afterwards are read and discarded until it closes its side, which
// gives the message time to arrive.
func (c *Conn) Disconnect(message component.IChatComponent) {
	if c.Disconnected {
		return
	}
	switch c.State {
	case types.LOGIN:
		c.WritePacket(&packet.PacketLoginDisconnect{Component: message})
	case types.PLAY:
		c.WritePacket(&packet.PacketPlayDisconnect{Component: message})
	}
	c.Disconnected = true
	if tc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		tc.CloseWrite()
		c.Conn.SetReadDeadline(time.Now().Add(disconnectGrace))
	} else {
		c.Conn.Close()
	}
}

// disconnectGrace is how long a disconnected client may keep its side open.
const disconnectGrace = time.Second

func (c *Conn) Active() bool {
	return !c.Disconnected
}
