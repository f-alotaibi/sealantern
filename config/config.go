package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
)

type Config struct {
	ListenAddress    string            `json:"listen_address"`
	Logs             bool              `json:"logs"`
	Compression      bool              `json:"enable_compression"`
	Threshold        int               `json:"compression_threshold"`
	CompressionLevel int               `json:"compression_level"`
	InfoFowarding    InfoFowardingType `json:"info_fowarding"`

	// MaxConnections limits open connections in total; 0 is unlimited.
	MaxConnections int `json:"max_connections"`
	// MaxConnectionsPerIP limits open connections from one IPv4 address or
	// one IPv6 /64 network; 0 is unlimited. It does not apply in bungee and bungeeguard modes,
	// where every player connects from the proxy's address.
	MaxConnectionsPerIP int `json:"max_connections_per_ip"`
	// BungeeGuardTokens are the tokens accepted in bungeeguard mode (more
	// than one allows rotating them).
	BungeeGuardTokens []string `json:"bungeeguard_tokens"`
	// TrustedProxies are the proxy addresses (IPs or CIDR ranges). They are
	// exempt from the per-IP limit, and in bungee/bungeeguard modes all
	// other addresses are refused.
	TrustedProxies []string `json:"trusted_proxies"`

	// MaxPacketsPerSecond disconnects a client that sends more packets
	// than this per second, averaged over a few seconds; 0 is unlimited.
	// Many client packets are rebroadcast to every player, so a flood
	// would otherwise be multiplied by the player count.
	MaxPacketsPerSecond int `json:"max_packets_per_second"`

	// ConnectionsPerSecond and ConnectionBurst limit how fast new
	// connections may be opened from one IPv4 address or IPv6 /64
	// (token bucket). LoginsPerSecond and LoginBurst do the same for login
	// attempts, which cost much more (a join sends chunks). A rate of 0 is
	// unlimited. Like the per-IP limit, they don't apply to proxies.
	ConnectionsPerSecond float64 `json:"connections_per_second"`
	ConnectionBurst      int     `json:"connection_burst"`
	LoginsPerSecond      float64 `json:"logins_per_second"`
	LoginBurst           int     `json:"login_burst"`
}

// DefaultMaxPacketsPerSecond leaves a vanilla client (about 20-40 packets
// per second) plenty of room. Gate uses the same default.
const DefaultMaxPacketsPerSecond = 500

func parsePrefix(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// IsTrustedProxy reports whether addr is listed in TrustedProxies.
func (c Config) IsTrustedProxy(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, s := range c.TrustedProxies {
		if p, err := parsePrefix(s); err == nil && p.Contains(addr) {
			return true
		}
	}
	return false
}

const (
	DefaultMaxConnections      = 1000
	DefaultMaxConnectionsPerIP = 8
)

// Default returns the configuration used for keys missing from config.json.
func Default() Config {
	return Config{
		ListenAddress:       ":25565",
		Threshold:           256,
		CompressionLevel:    -1,
		InfoFowarding:       InfoFowardingOfflineMode,
		MaxConnections:      DefaultMaxConnections,
		MaxConnectionsPerIP: DefaultMaxConnectionsPerIP,
		MaxPacketsPerSecond: DefaultMaxPacketsPerSecond,
		// Same defaults as minekube/Gate.
		ConnectionsPerSecond: 5,
		ConnectionBurst:      10,
		LoginsPerSecond:      0.4,
		LoginBurst:           3,
	}
}

// Parse reads a config.json document. Keys it doesn't contain keep their
// Default values; an explicit 0 limit means unlimited.
func Parse(data []byte) (Config, error) {
	c := Default()
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, err
	}
	return c, c.Validate()
}

// Validate reports whether c is a usable configuration.
func (c Config) Validate() error {
	switch c.InfoFowarding {
	case InfoFowardingOfflineMode, InfoFowardingBungeeMode:
	case InfoFowardingBungeeGuardMode:
		if len(c.BungeeGuardTokens) == 0 {
			return errors.New("info_fowarding is bungeeguard but bungeeguard_tokens is empty")
		}
		if slices.Contains(c.BungeeGuardTokens, "") {
			return errors.New("bungeeguard_tokens contains an empty token")
		}
	default:
		return fmt.Errorf("unknown info_fowarding %q (want offline, bungee or bungeeguard)", c.InfoFowarding)
	}
	for _, s := range c.TrustedProxies {
		if _, err := parsePrefix(s); err != nil {
			return fmt.Errorf("trusted_proxies: %q is not an IP or CIDR range", s)
		}
	}
	if c.ConnectionsPerSecond < 0 || c.LoginsPerSecond < 0 || c.ConnectionBurst < 0 || c.LoginBurst < 0 {
		return errors.New("rate quotas must be 0 (unlimited) or positive")
	}
	if (c.ConnectionsPerSecond > 0 && c.ConnectionBurst < 1) || (c.LoginsPerSecond > 0 && c.LoginBurst < 1) {
		return errors.New("a rate quota needs a burst of at least 1")
	}
	if c.MaxConnections < 0 || c.MaxConnectionsPerIP < 0 || c.MaxPacketsPerSecond < 0 {
		return errors.New("connection limits must be 0 (unlimited) or positive")
	}
	return nil
}

type InfoFowardingType string

const (
	InfoFowardingOfflineMode InfoFowardingType = "offline"
	InfoFowardingBungeeMode  InfoFowardingType = "bungee"
	// InfoFowardingBungeeGuardMode is bungee forwarding plus a secret token
	// the proxy adds (the BungeeGuard plugin), so only the proxy can log
	// players in even if the server's port is reachable.
	InfoFowardingBungeeGuardMode InfoFowardingType = "bungeeguard"
)

// Load reads and validates a config.json file.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	c, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}
