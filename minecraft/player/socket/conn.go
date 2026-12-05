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
	// order and the compression state are consistent) and appended to
	// pending. writeLoop, which owns the socket's write side, sends
	// everything pending in one write.
	writeMu       sync.Mutex
	outMu         sync.Mutex // guards pending and closeWriteReq
	pending       []byte
	closeWriteReq bool
	wake          chan struct{} // capacity 1: "pending has data"
	queuedBytes   atomic.Int64  // pending plus the batch being written
	closed        chan struct{}
	closeOnce     sync.Once
	disconnected  atomic.Bool
	keepAlive     atomic.Int64
	zw            *zlib.Writer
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

// maxRetainedBatch is the largest write buffer a connection keeps between
// writes; a bigger one from a burst is released instead of held forever.
const maxRetainedBatch = 256 << 10

func NewConn(conn net.Conn) *Conn {
	c := &Conn{
		Conn:   conn,
		Reader: &stream.ProtocolReader{Reader: bufio.NewReader(conn)},
		State:  types.HANDSHAKING,
		wake:   make(chan struct{}, 1),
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
	c.outMu.Lock()
	c.pending = append(c.pending, frame...)
	c.outMu.Unlock()
	c.signal()
	return nil
}

func (c *Conn) signal() {
	select {
	case c.wake <- struct{}{}:
	default: // already signalled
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

// writeLoop sends pending frames until the connection closes. Everything
// queued while the previous write was in flight goes out in a single
// write, so a burst costs one system call instead of one per packet. Each
// write has a deadline, so a client that stops reading is dropped instead
// of blocking anyone.
func (c *Conn) writeLoop() {
	var batch []byte
	for {
		select {
		case <-c.wake:
		case <-c.closed:
			return
		}
		c.outMu.Lock()
		batch, c.pending = c.pending, batch[:0]
		closeWrite := c.closeWriteReq
		c.outMu.Unlock()

		if len(batch) > 0 {
			c.Conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			_, err := c.Conn.Write(batch)
			c.queuedBytes.Add(-int64(len(batch)))
			if err != nil {
				c.Close()
				return
			}
			if cap(batch) > maxRetainedBatch {
				batch = nil
			}
		}
		if closeWrite {
			if tc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
				tc.CloseWrite()
			} else {
				c.Close()
			}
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
	c.outMu.Lock()
	c.closeWriteReq = true
	c.outMu.Unlock()
	c.signal()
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
