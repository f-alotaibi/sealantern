package sealantern

import (
	"sync"
	"time"
)

// quota is a token-bucket rate limiter per key: each key may spend burst
// events at once, refilled at rate events per second.
type quota struct {
	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
	sweeps    int // for tests
}

// quotaMaxBuckets caps memory. At the cap a new key evicts an existing
// bucket rather than being refused: refusing would let whoever filled the
// table lock out every new address, while eviction mostly hits the
// attacker's own buckets (they dominate the table). An evicted key just
// gets a fresh burst, which the concurrent connection limits still bound.
const quotaMaxBuckets = 1 << 16

// quotaSweepEvery limits how often full buckets are swept, so a table of
// buckets that haven't refilled can't make every call scan all of them.
const quotaSweepEvery = time.Second

type bucket struct {
	tokens float64
	last   time.Time
}

// quotaSweepAt is the bucket count at which full (idle) buckets are
// dropped; a full bucket behaves exactly like a missing one.
const quotaSweepAt = 4096

// allow spends one event for key at now. A rate of 0 or less is unlimited.
func (q *quota) allow(key string, now time.Time, rate float64, burst int) bool {
	if rate <= 0 {
		return true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.buckets == nil {
		q.buckets = map[string]*bucket{}
	}
	if len(q.buckets) >= quotaSweepAt && now.Sub(q.lastSweep) >= quotaSweepEvery {
		q.lastSweep = now
		q.sweeps++
		for k, b := range q.buckets {
			if b.tokens+now.Sub(b.last).Seconds()*rate >= float64(burst) {
				delete(q.buckets, k)
			}
		}
	}
	b, ok := q.buckets[key]
	if !ok {
		if len(q.buckets) >= quotaMaxBuckets {
			for k := range q.buckets { // map order is random: evict any one
				delete(q.buckets, k)
				break
			}
		}
		b = &bucket{tokens: float64(burst), last: now}
		q.buckets[key] = b
	}
	b.tokens = min(float64(burst), b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (q *quota) size() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.buckets)
}
