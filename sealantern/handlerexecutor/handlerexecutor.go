package handlerexecutor

import (
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
)

type HandlerExecutor interface {
	ExecuteHandler(conn *socket.Conn, packet protocol.Packet)
}
