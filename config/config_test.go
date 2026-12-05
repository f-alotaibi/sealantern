package config

import (
	"net/netip"
	"testing"
)

func TestParseAppliesDefaultsForMissingKeys(t *testing.T) {
	c, err := Parse([]byte(`{"listen_address": ":25565"}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.InfoFowarding != InfoFowardingOfflineMode {
		t.Errorf("forwarding = %q, want offline", c.InfoFowarding)
	}
	if c.MaxConnections != DefaultMaxConnections || c.MaxConnectionsPerIP != DefaultMaxConnectionsPerIP {
		t.Errorf("limits = %d/%d, want defaults %d/%d", c.MaxConnections, c.MaxConnectionsPerIP,
			DefaultMaxConnections, DefaultMaxConnectionsPerIP)
	}
}

func TestParseKeepsExplicitZero(t *testing.T) {
	c, err := Parse([]byte(`{"max_connections": 0, "max_connections_per_ip": 0}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxConnections != 0 || c.MaxConnectionsPerIP != 0 {
		t.Errorf("explicit 0 (unlimited) was replaced by defaults: %d/%d", c.MaxConnections, c.MaxConnectionsPerIP)
	}
}

func TestParseRejectsInvalidForwarding(t *testing.T) {
	for name, in := range map[string]string{
		"unknown mode":             `{"info_fowarding": "velocity"}`,
		"bungeeguard, no tokens":   `{"info_fowarding": "bungeeguard"}`,
		"bungeeguard, empty token": `{"info_fowarding": "bungeeguard", "bungeeguard_tokens": [""]}`,
		"negative limit":           `{"max_connections_per_ip": -1}`,
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := Parse([]byte(`{"info_fowarding": "bungeeguard", "bungeeguard_tokens": ["s3cret"]}`)); err != nil {
		t.Errorf("valid bungeeguard config rejected: %v", err)
	}
}

func TestTrustedProxies(t *testing.T) {
	c, err := Parse([]byte(`{"trusted_proxies": ["192.0.2.10", "10.1.0.0/16"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]bool{
		"192.0.2.10": true, "10.1.200.3": true, "192.0.2.11": false, "10.2.0.1": false,
	} {
		if got := c.IsTrustedProxy(netip.MustParseAddr(addr)); got != want {
			t.Errorf("IsTrustedProxy(%s) = %v, want %v", addr, got, want)
		}
	}
	if _, err := Parse([]byte(`{"trusted_proxies": ["not an ip"]}`)); err == nil {
		t.Error("invalid trusted_proxies entry accepted")
	}
}

func TestPacketRateLimitConfig(t *testing.T) {
	c, err := Parse([]byte(`{}`))
	if err != nil || c.MaxPacketsPerSecond != DefaultMaxPacketsPerSecond {
		t.Fatalf("default = %d, %v; want %d", c.MaxPacketsPerSecond, err, DefaultMaxPacketsPerSecond)
	}
	if _, err := Parse([]byte(`{"max_packets_per_second": -1}`)); err == nil {
		t.Error("negative packet limit accepted")
	}
}

func TestRateQuotaConfig(t *testing.T) {
	c, err := Parse([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.ConnectionsPerSecond != 5 || c.ConnectionBurst != 10 || c.LoginsPerSecond != 0.4 || c.LoginBurst != 3 {
		t.Errorf("defaults = %v/%d, %v/%d", c.ConnectionsPerSecond, c.ConnectionBurst, c.LoginsPerSecond, c.LoginBurst)
	}
	for _, in := range []string{`{"connections_per_second": -1}`, `{"login_burst": -1}`, `{"logins_per_second": 1, "login_burst": 0}`} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s accepted", in)
		}
	}
}
