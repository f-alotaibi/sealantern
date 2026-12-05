package packet

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
)

// readPacket decodes data (everything after the packet ID) the way the
// connection does: length is the number of data bytes.
func readPacket(p interface {
	Read(*stream.ProtocolReader, int) error
}, data []byte) error {
	r := &stream.ProtocolReader{Reader: bufio.NewReader(bytes.NewReader(data))}
	return p.Read(r, len(data))
}

func encode(f func(w *stream.ProtocolWriter)) []byte {
	var w stream.ProtocolWriter
	f(&w)
	return w.Bytes()
}

func TestPluginMessageRead(t *testing.T) {
	for _, channel := range []string{"MC|Brand", strings.Repeat("c", 200)} {
		payload := []byte("vanilla")
		data := encode(func(w *stream.ProtocolWriter) {
			w.WriteString(channel)
			w.Write(payload)
		})
		var p PacketPlayPluginMessage
		if err := readPacket(&p, data); err != nil {
			t.Fatalf("channel len %d: %v", len(channel), err)
		}
		if p.Channel != channel || !bytes.Equal(p.Data, payload) {
			t.Errorf("channel len %d: got %q / %q", len(channel), p.Channel, p.Data)
		}
	}
}

func TestPluginMessageLengthShorterThanChannel(t *testing.T) {
	data := encode(func(w *stream.ProtocolWriter) { w.WriteString(strings.Repeat("a", 50)) })
	r := &stream.ProtocolReader{Reader: bufio.NewReader(bytes.NewReader(data))}
	var p PacketPlayPluginMessage
	if err := p.Read(r, 3); err == nil {
		t.Fatal("expected error when length is shorter than the channel")
	}
}
