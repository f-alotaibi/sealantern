package command

import (
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/permission"
)

type CommandSource interface {
	permission.Subject
	SendMessage(msg component.IChatComponent)
}
