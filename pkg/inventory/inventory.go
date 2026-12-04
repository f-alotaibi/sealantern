package inventory

import "github.com/f-alotaibi/sealantern/minecraft/protocol"

type Inventory interface {
	ID() uint8
	Title() string
	Size() uint16
	Packets() []protocol.PacketOut
}
