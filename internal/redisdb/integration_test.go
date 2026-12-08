package redisdb

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/barats/keyline/internal/store"
)

// The integration suite runs against real servers (Redis 8 primary, Valkey
// secondary), env-gated per ADR 0006:
//
//	KEYLINE_INTEGRATION=1 go test ./internal/redisdb -run Integration
//
// Locally, scripts/dev-redis.sh starts the containers. Env:
//
//	KEYLINE_REDIS_ADDR    default 127.0.0.1:6379
//	KEYLINE_VALKEY_ADDR   default 127.0.0.1:6380
//	KEYLINE_AUTH_ADDR + KEYLINE_AUTH_PASSWORD   server with requirepass
//	KEYLINE_TLS_ADDR      TLS server (skip-verify profile path)
func integrationEnabled() bool { return os.Getenv("KEYLINE_INTEGRATION") == "1" }

func addrFromEnv(t *testing.T, env, fallback string) string {
	t.Helper()
	if v := os.Getenv(env); v != "" {
		return v
	}
	return fallback
}

func TestIntegrationRedis(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	p := testProfile(addrFromEnv(t, "KEYLINE_REDIS_ADDR", "127.0.0.1:6379"))
	s := NewSession(p, nil)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	c := s.Client()
	if err := c.Set(ctx, "keyline:integration", "ok", 0).Err(); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, err := c.Get(ctx, "keyline:integration").Result(); err != nil || got != "ok" {
		t.Fatalf("get = %q, %v", got, err)
	}
	info, err := c.Info(ctx, "server").Result()
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if !strings.Contains(info, "redis_version:") {
		t.Fatalf("INFO did not report redis_version: %.200s", info)
	}
	// DB selector groundwork: SELECT works on standalone servers.
	if err := c.Do(ctx, "SELECT", 2).Err(); err != nil {
		t.Fatalf("select db 2: %v", err)
	}
	if got, err := c.Do(ctx, "DBSIZE").Result(); err != nil {
		t.Fatalf("dbsize: %v", err)
	} else if got.(int64) != 0 {
		t.Logf("db 2 holds %d keys", got.(int64))
	}
}

func TestIntegrationValkey(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	p := testProfile(addrFromEnv(t, "KEYLINE_VALKEY_ADDR", "127.0.0.1:6380"))
	s := NewSession(p, nil)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	info, err := s.Client().Info(ctx, "server").Result()
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if !strings.Contains(info, "valkey_version:") {
		t.Fatalf("server did not report valkey_version: %.200s", info)
	}
	// Protocol drift check: RESP3 must work the same.
	if err := s.Client().Set(ctx, "keyline:integration", "ok", 0).Err(); err != nil {
		t.Fatalf("set: %v", err)
	}
}

func TestIntegrationAuthFailure(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	authAddr := os.Getenv("KEYLINE_AUTH_ADDR")
	if authAddr == "" || os.Getenv("KEYLINE_AUTH_PASSWORD") == "" {
		t.Skip("set KEYLINE_AUTH_ADDR and KEYLINE_AUTH_PASSWORD to test auth")
	}
	// The right password connects.
	right := NewSession(testProfile(authAddr), nil)
	defer right.Close()
	if err := right.Connect(context.Background(), os.Getenv("KEYLINE_AUTH_PASSWORD")); err != nil {
		t.Fatalf("connect with the right password: %v", err)
	}
	// A wrong password produces the inline auth message.
	wrong := NewSession(testProfile(authAddr), nil)
	defer wrong.Close()
	err := wrong.Connect(context.Background(), "definitely-wrong")
	if err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("err = %v, want the friendly auth message", err)
	}
}

func TestIntegrationTLS(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	tlsAddr := os.Getenv("KEYLINE_TLS_ADDR")
	if tlsAddr == "" {
		t.Skip("set KEYLINE_TLS_ADDR to test TLS (self-signed servers use the skip-verify profile path)")
	}
	p := testProfile(tlsAddr)
	p.TLS = store.TLS{Enabled: true, InsecureSkipVerify: true}
	s := NewSession(p, nil)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect over TLS: %v", err)
	}
	if _, err := s.Client().Ping(ctx).Result(); err != nil {
		t.Fatalf("ping: %v", err)
	}
}

func TestIntegrationTLSVerificationRejectsSelfSigned(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	tlsAddr := os.Getenv("KEYLINE_TLS_ADDR")
	if tlsAddr == "" {
		t.Skip("set KEYLINE_TLS_ADDR to test TLS")
	}
	// Verification stays on: a self-signed cert must fail with the TLS
	// message, never silently connect.
	p := testProfile(tlsAddr)
	p.TLS = store.TLS{Enabled: true}
	s := NewSession(p, nil)
	defer s.Close()

	err := s.Connect(context.Background(), "")
	if err == nil {
		t.Fatal("connect succeeded against a self-signed certificate with verification on")
	}
	if !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("err = %v, want a TLS message", err)
	}
}
