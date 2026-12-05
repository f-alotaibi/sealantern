package sealantern

import (
	"sync"
	"time"
)

// quota is a token-bucket rate limiter per key: each key may spend burst
// events at once, refilled at rate events per second.
type quota struct {
	mu      sync.Mutex
	buckets map[string]*bucket
}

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
	if len(q.buckets) >= quotaSweepAt {
		for k, b := range q.buckets {
			if b.tokens+now.Sub(b.last).Seconds()*rate >= float64(burst) {
				delete(q.buckets, k)
			}
		}
	}
	b, ok := q.buckets[key]
	if !ok {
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
