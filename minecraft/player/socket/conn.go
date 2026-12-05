package socket

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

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

	// frames reads packet frames; frame and frameReader decode the current
	// packet. All are reused across packets.
	frames      stream.FrameReader
	frame       bytes.Reader
	frameReader *stream.ProtocolReader

	// Outgoing packets are encoded by the caller under writeMu (so the
	// order and the compression state are consistent) and appended to
	// pending. writeLoop, which owns the socket's write side, sends
	// everything pending in one write.
	writeMu       sync.Mutex
	scratch       stream.ProtocolWriter // packet body being encoded; guarded by writeMu
	outMu         sync.Mutex            // guards pending and closeWriteReq
	pending       []byte
	closeWriteReq bool
	wake          chan struct{} // capacity 1: "pending has data"
	flushNow      chan struct{} // capacity 1: "don't wait for the flush window"
	opts          Options
	queuedBytes   atomic.Int64 // pending plus the batch being written
	closed        chan struct{}
	closeOnce     sync.Once
	disconnected  atomic.Bool
	keepAlive     atomic.Int64

	// Packet rate accounting; only the reading goroutine touches these.
	rateStart time.Time
	rateCount int
}

// Options configure a connection. Zero durations and limits take the
// defaults below; the compression fields are used as given (a server fills
// them from its config).
type Options struct {
	// CompressionThreshold is the packet size from which packets are
	// compressed once compression is on (the value sent in Set Compression).
	CompressionThreshold int
	// CompressionLevel is the zlib level (-1 is zlib's default).
	CompressionLevel int
	// LogPackets logs every packet at debug level.
	LogPackets bool
	// FlushDelay is how long the connection collects outgoing packets
	// before writing them, so a burst goes out in one system call. The
	// client processes packets 20 times a second, so a few milliseconds
	// are invisible to players. Negative writes as soon as possible.
	FlushDelay time.Duration
	// ReadTimeout drops a client that sends nothing for this long (vanilla
	// uses 30s; a playing client sends a packet every tick).
	ReadTimeout time.Duration
	// WriteTimeout drops a client that stops reading its socket.
	WriteTimeout time.Duration
	// MaxQueuedBytes drops a client that falls this far behind.
	MaxQueuedBytes int64
}

// Defaults for zero Options fields.
const (
	DefaultFlushDelay           = 2 * time.Millisecond
	DefaultReadTimeout          = 30 * time.Second
	DefaultWriteTimeout         = 30 * time.Second
	DefaultMaxQueuedBytes int64 = 8 << 20
)

// DefaultOptions returns the options NewConn uses.
func DefaultOptions() Options {
	return Options{CompressionThreshold: 256, CompressionLevel: -1}.withDefaults()
}

func (o Options) withDefaults() Options {
	if o.FlushDelay == 0 {
		o.FlushDelay = DefaultFlushDelay
	}
	if o.ReadTimeout == 0 {
		o.ReadTimeout = DefaultReadTimeout
	}
	if o.WriteTimeout == 0 {
		o.WriteTimeout = DefaultWriteTimeout
	}
	if o.MaxQueuedBytes == 0 {
		o.MaxQueuedBytes = DefaultMaxQueuedBytes
	}
	return o
}

// flushBytes ends the flush window early once this much is pending.
const flushBytes = 64 << 10

// disconnectGrace is how long a disconnected client may keep its side open.
const disconnectGrace = time.Second

// maxRetainedBuffer is the largest buffer a connection keeps between
// packets; one grown by a burst (chunk data at join) is released instead
// of held for the connection's lifetime.
const maxRetainedBuffer = 16 << 10

// NewConn wraps conn with DefaultOptions.
func NewConn(conn net.Conn) *Conn {
	return NewConnWithOptions(conn, DefaultOptions())
}

// NewConnWithOptions wraps conn; zero fields in opts take the defaults.
func NewConnWithOptions(conn net.Conn, opts Options) *Conn {
	c := &Conn{
		Conn:     conn,
		Reader:   &stream.ProtocolReader{Reader: bufio.NewReader(conn)},
		State:    types.HANDSHAKING,
		wake:     make(chan struct{}, 1),
		flushNow: make(chan struct{}, 1),
		opts:     opts.withDefaults(),
		closed:   make(chan struct{}),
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
	scratch := &c.scratch
	if sizeHint(packetOut) > maxRetainedBuffer {
		// Large packets (chunk data) borrow a buffer shared across
		// connections instead of growing a fresh one every time.
		scratch = getLargeWriter()
		defer putLargeWriter(scratch)
	}
	body, err := encodeBody(scratch, packetOut, int(id))
	if err != nil {
		return fmt.Errorf("encode %T: %w", packetOut, err)
	}
	if c.opts.LogPackets && id != 0x26 {
		slog.Debug("packet out", "id", id, "type", reflect.TypeOf(packetOut), "packet", fmt.Sprint(packetOut))
	}
	err = c.enqueue(body, nil)
	if c.scratch.Cap() > maxRetainedBuffer {
		c.scratch = stream.ProtocolWriter{}
	}
	return err
}

// enqueue appends a frame to the pending buffer and wakes the writer:
// either the frame for body, or an already built frame. A client more
// than maxQueuedBytes behind is dropped.
func (c *Conn) enqueue(body, frame []byte) error {
	c.outMu.Lock()
	before := len(c.pending)
	if frame != nil {
		c.pending = append(c.pending, frame...)
	} else {
		c.pending = appendFrame(c.pending, body, c.Compression, c.opts.CompressionThreshold, c.opts.CompressionLevel)
	}
	n := len(c.pending) - before
	if c.queuedBytes.Add(int64(n)) > c.opts.MaxQueuedBytes {
		c.pending = c.pending[:before]
		c.outMu.Unlock()
		slog.Debug("dropping slow client", "remote", c.RemoteAddr().String(), "queued", c.queuedBytes.Load())
		c.Close()
		return errors.New("send queue full")
	}
	full := len(c.pending) >= flushBytes
	c.outMu.Unlock()
	signal(c.wake)
	if full {
		signal(c.flushNow)
	}
	return nil
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default: // already signalled
	}
}

// encodeBody writes the packet ID and data into w and returns them. The
// result aliases w and is only valid until w is used again.
func encodeBody(w *stream.ProtocolWriter, p protocol.PacketOut, id int) (body []byte, err error) {
	// A panic in a packet's Write (e.g. metadata holding the wrong type)
	// becomes an error: broadcasts encode on the sender's goroutine.
	defer func() {
		if r := recover(); r != nil {
			body, err = nil, fmt.Errorf("panic while encoding: %v", r)
		}
	}()
	w.Reset()
	w.Grow(5 + sizeHint(p))
	w.WriteVarInt(id)
	if err := p.Write(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

// appendFrame appends the frame for body (packet ID and data) to dst:
// length-prefixed, and in the compressed format when compressed is set,
// with bodies at or above threshold zlib-compressed at level.
func appendFrame(dst, body []byte, compressed bool, threshold, level int) []byte {
	if !compressed {
		dst = appendVarInt(dst, len(body))
		return append(dst, body...)
	}
	if len(body) < threshold {
		dst = appendVarInt(dst, 1+len(body)) // Data Length 0 takes one byte
		dst = append(dst, 0)
		return append(dst, body...)
	}
	zb := zbufPool.Get().(*bytes.Buffer)
	zb.Reset()
	zw, pool := zlibWriter(zb, level)
	zw.Write(body)
	zw.Close()
	pool.Put(zw)

	var dl [5]byte
	dataLength := appendVarInt(dl[:0], len(body))
	dst = appendVarInt(dst, len(dataLength)+zb.Len())
	dst = append(dst, dataLength...)
	dst = append(dst, zb.Bytes()...)
	zbufPool.Put(zb)
	return dst
}

func appendVarInt(dst []byte, v int) []byte {
	u := uint32(int32(v))
	for u >= 0x80 {
		dst = append(dst, byte(u)|0x80)
		u >>= 7
	}
	return append(dst, byte(u))
}

// sizeHint returns a packet's encoded size if it can tell (chunk packets
// can), or 0.
func sizeHint(p protocol.PacketOut) int {
	if h, ok := p.(interface{ SizeHint() int }); ok {
		return h.SizeHint()
	}
	return 0
}

// largeWriters is a small free list of encode buffers for packets above
// maxRetainedBuffer (chunk data), shared by all connections. Unlike a
// sync.Pool it isn't emptied by garbage collection, which large
// allocations trigger often, so reuse is reliable; it holds at most
// cap(largeWriters) buffers of at most a frame each.
var largeWriters = make(chan *stream.ProtocolWriter, 4)

func getLargeWriter() *stream.ProtocolWriter {
	select {
	case w := <-largeWriters:
		return w
	default:
		return new(stream.ProtocolWriter)
	}
}

func putLargeWriter(w *stream.ProtocolWriter) {
	if w.Cap() > stream.MaxPacketLength+64 {
		return // don't keep anything bigger than a frame
	}
	select {
	case largeWriters <- w:
	default: // the list is full; let it be collected
	}
}

// zlib writers are large, so they are pooled rather than kept per
// connection: one pool per compression level (HuffmanOnly..BestCompression).
var (
	zlibPools [zlib.BestCompression - zlib.HuffmanOnly + 1]sync.Pool
	zbufPool  = sync.Pool{New: func() any { return new(bytes.Buffer) }}
)

// zlibWriter returns a writer at level writing to w, and the pool to put
// it back into.
func zlibWriter(w io.Writer, level int) (*zlib.Writer, *sync.Pool) {
	if level < zlib.HuffmanOnly || level > zlib.BestCompression {
		level = zlib.DefaultCompression
	}
	pool := &zlibPools[level-zlib.HuffmanOnly]
	if zw, ok := pool.Get().(*zlib.Writer); ok {
		zw.Reset(w)
		return zw, pool
	}
	zw, _ := zlib.NewWriterLevel(w, level)
	return zw, pool
}

// Prepared is a packet encoded once for sending to many connections, so a
// broadcast does not re-encode (or re-compress) it for every recipient.
// Changing the packet after Prepare does not affect what is sent.
type Prepared struct {
	registered bool
	err        error
	body       []byte
	plain      []byte

	mu             sync.Mutex // guards the compressed form
	compressedFor  [2]int     // threshold and level of compressedForm
	compressedForm []byte
}

// Prepare encodes p for WritePrepared.
func Prepare(p protocol.PacketOut) *Prepared {
	id := packet.GetPacketIDFromClientPacket(reflect.TypeOf(p).Elem())
	if id == -1 {
		return &Prepared{}
	}
	var w stream.ProtocolWriter
	body, err := encodeBody(&w, p, int(id))
	if err != nil {
		return &Prepared{registered: true, err: fmt.Errorf("encode %T: %w", p, err)}
	}
	return &Prepared{registered: true, body: body, plain: appendFrame(nil, body, false, 0, 0)}
}

// compressed returns the compressed frame for threshold and level,
// encoding it on first use (all recipients normally share one setting).
func (p *Prepared) compressed(threshold, level int) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.compressedForm == nil || p.compressedFor != [2]int{threshold, level} {
		p.compressedForm = appendFrame(nil, p.body, true, threshold, level)
		p.compressedFor = [2]int{threshold, level}
	}
	return p.compressedForm
}

// WritePrepared queues a prepared packet, like WritePacket.
func (c *Conn) WritePrepared(p *Prepared) error {
	if !p.registered {
		return nil
	}
	if p.err != nil {
		return p.err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if !c.Active() {
		return nil
	}
	frame := p.plain
	if c.Compression {
		frame = p.compressed(c.opts.CompressionThreshold, c.opts.CompressionLevel)
	}
	return c.enqueue(nil, frame)
}

// writeLoop sends pending frames until the connection closes. Everything
// queued while the previous write was in flight goes out in a single
// write, so a burst costs one system call instead of one per packet. Each
// write has a deadline, so a client that stops reading is dropped instead
// of blocking anyone.
func (c *Conn) writeLoop() {
	var batch []byte
	var window *time.Timer
	if c.opts.FlushDelay > 0 {
		window = time.NewTimer(c.opts.FlushDelay)
		window.Stop()
	}
	for {
		select {
		case <-c.wake:
		case <-c.closed:
			return
		}
		if window != nil {
			window.Reset(c.opts.FlushDelay)
			select {
			case <-window.C:
			case <-c.flushNow:
				window.Stop()
			case <-c.closed:
				return
			}
		}
		c.outMu.Lock()
		batch, c.pending = c.pending, batch[:0]
		closeWrite := c.closeWriteReq
		c.outMu.Unlock()

		if len(batch) > 0 {
			c.Conn.SetWriteDeadline(time.Now().Add(c.opts.WriteTimeout))
			_, err := c.Conn.Write(batch)
			c.queuedBytes.Add(-int64(len(batch)))
			if err != nil {
				c.Close()
				return
			}
			if cap(batch) > maxRetainedBuffer {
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
		c.Conn.SetReadDeadline(time.Now().Add(c.opts.ReadTimeout))
	}
	body, err := c.frames.Read(c.Reader, c.Compression, c.opts.CompressionThreshold)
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
	if pk != nil && err == nil {
		if unread := c.frame.Len() + c.frameReader.Buffered(); unread > 0 {
			slog.Debug("packet decoder left bytes unread", "type", reflect.TypeOf(pk), "id", id, "unread", unread)
		}
	}
	return id, pk, err
}

// HandlePacket decodes packet id from reader, which holds length bytes of
// packet data. It returns nil for packets unknown in the current state.
func (c *Conn) HandlePacket(id int, length int, reader *stream.ProtocolReader) (handledPacket protocol.PacketIn, err error) {
	typ := packet.GetPacketTypeFromRegistry(c.State, id)

	if typ == nil {
		if c.opts.LogPackets {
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
	signal(c.wake)
	signal(c.flushNow)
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

// packetWindow is the period the packet rate is averaged over, so short
// legitimate bursts are fine. A variable so tests can shorten it.
var packetWindow = 7 * time.Second

// AllowPacket counts one packet received and reports whether the client
// is still within maxPerSecond, averaged over packetWindow. 0 is
// unlimited. Only the connection's reading goroutine calls it.
func (c *Conn) AllowPacket(maxPerSecond int) bool {
	if maxPerSecond <= 0 {
		return true
	}
	now := time.Now()
	if now.Sub(c.rateStart) >= packetWindow {
		c.rateStart, c.rateCount = now, 0
	}
	c.rateCount++
	return float64(c.rateCount) <= float64(maxPerSecond)*packetWindow.Seconds()
}
