package store

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// URI holds the fields a pasted redis:// or rediss:// URI pre-fills in the
// connection editor (Tech_Design §3): scheme → TLS, path → db.
type URI struct {
	TLS      bool
	Addr     string // host:port, port defaulted to 6379
	Username string
	Password string
	DB       int
	HasDB    bool // the URI carried an explicit /db path
}

// ParseRedisURI parses a Redis connection URI. Accepted forms:
//
//	redis://[:password@]host[:port][/db]
//	rediss://[user:password@]host[:port][/db]
//
// Query parameters (redis-insight style ssl_cert_reqs and friends) are
// ignored on purpose: the editor's TLS fields own those choices.
func ParseRedisURI(raw string) (URI, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil {
		return URI{}, fmt.Errorf("invalid URI: %w", err)
	}
	var out URI
	switch strings.ToLower(parsed.Scheme) {
	case "redis":
	case "rediss":
		out.TLS = true
	default:
		return URI{}, fmt.Errorf("scheme must be redis:// or rediss://, got %q", parsed.Scheme)
	}
	if parsed.Host == "" {
		return URI{}, fmt.Errorf("URI has no host: %q", raw)
	}
	if parsed.User != nil {
		out.Username = parsed.User.Username()
		out.Password, _ = parsed.User.Password()
	}
	out.Addr = parsed.Host
	if parsed.Port() == "" {
		out.Addr += ":6379"
	}
	if p := strings.TrimPrefix(parsed.Path, "/"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return URI{}, fmt.Errorf("database path must be a number, got %q", p)
		}
		out.DB = n
		out.HasDB = true
	}
	return out, nil
}
