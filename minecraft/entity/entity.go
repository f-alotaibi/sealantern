package entity

import "uuid"

type Entity interface {
	ID() int32
	UUID() uuid.UUID
}
