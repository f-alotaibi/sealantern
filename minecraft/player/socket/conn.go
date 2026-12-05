package socket

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"reflect"
	"sync"
	"sync/atomic"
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
	Reader      *stream.ProtocolReader
	Username    string
	UUID        uuid.UUID
	Compression bool

	ProxyData []string

	State    types.State
	Protocol int32

	// frame and frameReader decode the current packet; reused across packets.
	frame       bytes.Reader
	frameReader *stream.ProtocolReader

	// Outgoing packets are encoded by the caller under writeMu (so the
	// order and the compression state are consistent) and queued for
	// writeLoop, which owns the socket's write side.
	writeMu      sync.Mutex
	queue        chan []byte
	queuedBytes  atomic.Int64
	closed       chan struct{}
	closeOnce    sync.Once
	disconnected atomic.Bool
	keepAlive    atomic.Int64
	zw           *zlib.Writer
}

// Limits for a connection. Variables so tests can shorten them.
var (
	// readTimeout drops a client that sends nothing for this long
	// (vanilla uses 30s; a playing client sends a packet every tick).
	readTimeout = 30 * time.Second
	// writeTimeout drops a client that stops reading its socket.
	writeTimeout = 30 * time.Second
	// maxQueuedBytes drops a client that falls this far behind.
	maxQueuedBytes int64 = 8 << 20
)

// disconnectGrace is how long a disconnected client may keep its side open.
const disconnectGrace = time.Second

// closeWrite is queued after a disconnect packet; writeLoop half-closes
// the socket when it reaches it.
var closeWrite = []byte{}

func NewConn(conn net.Conn) *Conn {
	c := &Conn{
		Conn:   conn,
		Reader: &stream.ProtocolReader{Reader: bufio.NewReader(conn)},
		State:  types.HANDSHAKING,
		queue:  make(chan []byte, 4096),
		closed: make(chan struct{}),
	}
	go c.writeLoop()
	return c
}

// WritePacket encodes packetOut and queues it for sending. It never blocks
// on the network. It returns encoding errors; a client whose queue
// overflows is disconnected. Packets of unregistered types, and packets
// written after Disconnect, are dropped.
func (c *Conn) WritePacket(packetOut protocol.PacketOut) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if !c.Active() {
		return nil
	}
	return c.writePacketLocked(packetOut)
}

func (c *Conn) writePacketLocked(packetOut protocol.PacketOut) error {
	id := packet.GetPacketIDFromClientPacket(reflect.TypeOf(packetOut).Elem())
	if id == -1 {
		return nil
	}
	frame, err := c.encode(packetOut, int(id))
	if err != nil {
		return fmt.Errorf("encode %T: %w", packetOut, err)
	}
	if config.LanternConfig.Logs && id != 0x26 {
		slog.Debug("packet out", "id", id, "type", reflect.TypeOf(packetOut), "packet", fmt.Sprint(packetOut))
	}
	if c.queuedBytes.Add(int64(len(frame))) > maxQueuedBytes {
		slog.Debug("dropping slow client", "remote", c.RemoteAddr().String(), "queued", c.queuedBytes.Load())
		c.Close()
		return errors.New("send queue full")
	}
	select {
	case c.queue <- frame:
		return nil
	default:
		c.Close()
		return errors.New("send queue full")
	}
}

// encode returns the full frame for a packet: length, then the packet ID
// and data, compressed according to the protocol once compression is on.
func (c *Conn) encode(p protocol.PacketOut, id int) ([]byte, error) {
	var body stream.ProtocolWriter
	body.WriteVarInt(id)
	if err := p.Write(&body); err != nil {
		return nil, err
	}
	data := body.Bytes()

	var out stream.ProtocolWriter
	if !c.Compression {
		out.WriteVarInt(len(data))
		out.Write(data)
		return out.Bytes(), nil
	}

	var payload stream.ProtocolWriter
	if len(data) < config.LanternConfig.Threshold {
		payload.WriteVarInt(0)
		payload.Write(data)
	} else {
		payload.WriteVarInt(len(data))
		if c.zw == nil {
			level := config.LanternConfig.CompressionLevel
			if level < zlib.HuffmanOnly || level > zlib.BestCompression {
				level = zlib.DefaultCompression
			}
			c.zw, _ = zlib.NewWriterLevel(&payload.Buffer, level)
		} else {
			c.zw.Reset(&payload.Buffer)
		}
		c.zw.Write(data)
		if err := c.zw.Close(); err != nil {
			return nil, err
		}
	}
	out.WriteVarInt(payload.Len())
	out.Write(payload.Bytes())
	return out.Bytes(), nil
}

// writeLoop sends queued frames until the connection closes. Each write
// has a deadline, so a client that stops reading is dropped instead of
// blocking anyone.
func (c *Conn) writeLoop() {
	for {
		select {
		case frame := <-c.queue:
			if len(frame) == 0 {
				if tc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
					tc.CloseWrite()
				} else {
					c.Close()
				}
				continue
			}
			c.Conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			_, err := c.Conn.Write(frame)
			c.queuedBytes.Add(-int64(len(frame)))
			if err != nil {
				c.Close()
				return
			}
		case <-c.closed:
			return
		}
	}
}

// Close closes the connection immediately, dropping anything still queued.
func (c *Conn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.disconnected.Store(true)
		close(c.closed)
		err = c.Conn.Close()
	})
	return err
}

// ReadPacket reads the next packet frame and decodes it. Decoding reads
// only from that frame, so a decoder that reads too little or too much
// cannot desynchronise the stream. pk is nil for packets the server does
// not know; they are skipped.
func (c *Conn) ReadPacket() (id int, pk protocol.PacketIn, err error) {
	if c.Active() {
		c.Conn.SetReadDeadline(time.Now().Add(readTimeout))
	}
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
// gives the message time to arrive. It is safe to call from any goroutine.
func (c *Conn) Disconnect(message component.IChatComponent) {
	c.writeMu.Lock()
	if !c.Active() {
		c.writeMu.Unlock()
		return
	}
	switch c.State {
	case types.LOGIN:
		c.writePacketLocked(&packet.PacketLoginDisconnect{Component: message})
	case types.PLAY:
		c.writePacketLocked(&packet.PacketPlayDisconnect{Component: message})
	}
	c.disconnected.Store(true)
	select {
	case c.queue <- closeWrite:
	default:
		c.Close()
	}
	c.writeMu.Unlock()
	c.Conn.SetReadDeadline(time.Now().Add(disconnectGrace))
}

// Active reports whether the connection has not been disconnected or closed.
func (c *Conn) Active() bool {
	return !c.disconnected.Load()
}

// ExpectKeepAlive records the ID of the keepalive just sent.
func (c *Conn) ExpectKeepAlive(id int) { c.keepAlive.Store(int64(id)) }

// AckKeepAlive reports whether id answers the expected keepalive, and clears it.
func (c *Conn) AckKeepAlive(id int) bool {
	return c.keepAlive.CompareAndSwap(int64(id), 0)
}
