package redisdb

import (
	"crypto/tls"
	"net"

	"github.com/barats/keyline/internal/store"
)

// TLSConfig builds the go-redis TLS options from a profile's TLS block.
// A nil config means plain TCP. The server name falls back to the host of
// addr so `redis://host:port` URIs verify against the host they name.
func TLSConfig(t store.TLS, addr string) *tls.Config {
	if !t.Enabled {
		return nil
	}
	serverName := t.ServerName
	if serverName == "" {
		if host, _, err := net.SplitHostPort(addr); err == nil {
			serverName = host
		}
	}
	return &tls.Config{
		ServerName:         serverName,
		InsecureSkipVerify: t.InsecureSkipVerify,
		MinVersion:         tls.VersionTLS12,
	}
}
