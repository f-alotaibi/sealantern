package sealantern

import (
	"fmt"
	"testing"
	"time"
)

func TestQuotaAllowsBurstThenRate(t *testing.T) {
	var q quota
	now := time.Unix(1000, 0)
	for i := range 3 {
		if !q.allow("a", now, 1, 3) {
			t.Fatalf("event %d within the burst refused", i+1)
		}
	}
	if q.allow("a", now, 1, 3) {
		t.Fatal("event beyond the burst allowed")
	}
	if !q.allow("b", now, 1, 3) {
		t.Fatal("another key shares the budget")
	}
	if !q.allow("a", now.Add(time.Second), 1, 3) {
		t.Fatal("budget not refilled after one second at 1/s")
	}
	if q.allow("a", now.Add(time.Second), 1, 3) {
		t.Fatal("refilled more than the rate allows")
	}
}

func TestQuotaZeroRateIsUnlimited(t *testing.T) {
	var q quota
	for range 100 {
		if !q.allow("a", time.Unix(0, 0), 0, 0) {
			t.Fatal("rate 0 must not limit")
		}
	}
}

// Buckets that have refilled completely are forgotten, so many distinct
// addresses cannot grow memory without bound.
func TestQuotaForgetsIdleKeys(t *testing.T) {
	var q quota
	now := time.Unix(1000, 0)
	for i := range quotaSweepAt + 10 {
		q.allow(string(rune(i)), now, 1, 2)
	}
	q.allow("late", now.Add(time.Minute), 1, 2) // everyone else has refilled by now
	if n := q.size(); n > 10 {
		t.Fatalf("%d buckets kept after all of them refilled", n)
	}
}

// With many addresses that have not refilled, sweeping on every call made
// each new connection scan every bucket. Sweeps must be rate-limited.
func TestQuotaSweepsAtMostOncePerInterval(t *testing.T) {
	var q quota
	now := time.Unix(1000, 0)
	for i := range quotaSweepAt * 2 {
		q.allow(fmt.Sprint(i), now, 1, 2)
	}
	if q.sweeps > 1 {
		t.Fatalf("%d sweeps within one interval, want at most 1", q.sweeps)
	}
}

// Memory stays bounded even when no bucket has refilled.
func TestQuotaHasAHardCap(t *testing.T) {
	var q quota
	now := time.Unix(1000, 0)
	for i := range quotaMaxBuckets + 1000 {
		q.allow(fmt.Sprint(i), now, 1, 2)
	}
	if n := q.size(); n > quotaMaxBuckets {
		t.Fatalf("%d buckets tracked, cap is %d", n, quotaMaxBuckets)
	}
}
