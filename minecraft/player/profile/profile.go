package profile

import "uuid"

type PlayerProfile struct {
	UUID       uuid.UUID
	Name       string
	Properties []Property
}
