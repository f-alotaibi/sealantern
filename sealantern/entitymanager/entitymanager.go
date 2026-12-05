package entitymanager

import "sync/atomic"

var eid atomic.Int32

// NextEID returns a new entity ID, unique even under concurrent calls.
func NextEID() int32 {
	return eid.Add(1)
}
