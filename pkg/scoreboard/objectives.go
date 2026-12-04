package scoreboard

import (
	"github.com/f-alotaibi/sealantern/minecraft/types"
)

type ScoreboardObjective struct {
	Name        string
	DisplayName string
	RenderType  types.ObjectiveRenderType
}
