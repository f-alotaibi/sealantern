package protocol

import (
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
)

type Packet any

// Server
type PacketIn interface {
	Packet
	Read(*stream.ProtocolReader, int) error
}

// Client
type PacketOut interface {
	Packet
	Write(*stream.ProtocolWriter) error
}
