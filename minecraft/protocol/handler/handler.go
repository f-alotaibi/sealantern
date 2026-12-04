package handler

import (
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
)

type SocketHandler interface {
	Handle(p *socket.Conn, packet protocol.Packet)
}

type PlayerHandler interface {
	Handle(p *connplayer.ConnectedPlayer, packet protocol.Packet)
}
