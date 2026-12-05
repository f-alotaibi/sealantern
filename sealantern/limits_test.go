package sealantern

import (
	"net/netip"
	"testing"
)

// One IPv6 user usually controls a whole /64, so per-IP limits must count
// the /64, not the exact address. IPv4 stays exact (a /24 would lump
// unrelated users together); IPv4-mapped IPv6 counts as its IPv4 address.
func TestLimitKey(t *testing.T) {
	same := [][2]string{
		{"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff"},
		{"::ffff:192.0.2.7", "192.0.2.7"},
	}
	for _, c := range same {
		if a, b := limitKey(netip.MustParseAddr(c[0])), limitKey(netip.MustParseAddr(c[1])); a != b {
			t.Errorf("%s and %s got different keys %q and %q", c[0], c[1], a, b)
		}
	}
	different := [][2]string{
		{"2001:db8:1:2::1", "2001:db8:1:3::1"},
		{"192.0.2.7", "192.0.2.8"},
	}
	for _, c := range different {
		if a, b := limitKey(netip.MustParseAddr(c[0])), limitKey(netip.MustParseAddr(c[1])); a == b {
			t.Errorf("%s and %s share the key %q", c[0], c[1], a)
		}
	}
}

// Addresses in the same /64 share one per-IP budget.
func TestPerIPLimitCountsIPv6Slash64(t *testing.T) {
	var l connLimiter
	if _, ok := l.acquire(limitKey(netip.MustParseAddr("2001:db8::1")), 0, 1); !ok {
		t.Fatal("first connection refused")
	}
	if _, ok := l.acquire(limitKey(netip.MustParseAddr("2001:db8::2")), 0, 1); ok {
		t.Fatal("a second address in the same /64 got its own per-IP budget")
	}
}
