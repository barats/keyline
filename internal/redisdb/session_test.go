package redisdb

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/barats/keyline/internal/store"
)

func testProfile(addr string) store.Profile {
	return store.Profile{Name: "test", Mode: store.ModeDirect, Addrs: []string{addr}}
}

// statusLog records onChange calls.
type statusLog struct {
	mu     sync.Mutex
	events []string // "status:err" per call
}

func (l *statusLog) onChange(s Status, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := s.String()
	if msg != "" {
		e += ": " + msg
	}
	l.events = append(l.events, e)
}

func (l *statusLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *statusLog) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) == 0 {
		return ""
	}
	return l.events[len(l.events)-1]
}

func TestConnectHappyPath(t *testing.T) {
	mr := miniredis.RunT(t)
	log := &statusLog{}
	s := NewSession(testProfile(mr.Addr()), log.onChange)
	defer s.Close()

	if err := s.Connect(context.Background(), ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if got := log.last(); got != "connected" {
		t.Fatalf("last event = %q, want connected", got)
	}
	if s.Context().Err() != nil {
		t.Fatal("session context closed after connect")
	}
	client := s.Client()
	if client == nil {
		t.Fatal("client is nil after connect")
	}
	if err := client.Set(context.Background(), "k", "v", 0).Err(); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, err := client.Get(context.Background(), "k").Result(); err != nil || got != "v" {
		t.Fatalf("get = %q, %v", got, err)
	}
	if _, msg := s.Status(); msg != "" {
		t.Fatalf("connected session reports an error: %q", msg)
	}
}

func TestConnectEventsSequence(t *testing.T) {
	mr := miniredis.RunT(t)
	log := &statusLog{}
	s := NewSession(testProfile(mr.Addr()), log.onChange)
	defer s.Close()

	if err := s.Connect(context.Background(), ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	events := log.snapshot()
	if len(events) < 2 || events[0] != "connecting" || events[len(events)-1] != "connected" {
		t.Fatalf("events = %v", events)
	}
}

func TestConnectWrongPassword(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.RequireAuth("real-password")
	log := &statusLog{}
	s := NewSession(testProfile(mr.Addr()), log.onChange)
	defer s.Close()

	err := s.Connect(context.Background(), "wrong-password")
	if err == nil {
		t.Fatal("connect succeeded with a wrong password")
	}
	if !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("error is not the friendly auth message: %v", err)
	}
	if got := log.last(); !strings.HasPrefix(got, "error: authentication") {
		t.Fatalf("last event = %q", got)
	}
	if _, msg := s.Status(); !strings.Contains(msg, "authentication") {
		t.Fatalf("status error = %q", msg)
	}
}

func TestConnectMissingPassword(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.RequireAuth("real-password")
	s := NewSession(testProfile(mr.Addr()), nil)
	defer s.Close()

	// No password sent: the server answers NOAUTH, the same inline
	// vocabulary applies.
	err := s.Connect(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("err = %v, want the auth message", err)
	}
}

func TestConnectRefused(t *testing.T) {
	// A port with nothing listening.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	s := NewSession(testProfile(addr), nil)
	defer s.Close()

	start := time.Now()
	err = s.Connect(context.Background(), "")
	if err == nil {
		t.Fatal("connect succeeded on a closed port")
	}
	if !strings.Contains(err.Error(), "refused") {
		t.Fatalf("error = %q, want a refused message", err.Error())
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("dial took %s, the timeouts should bound it well below", elapsed)
	}
}

func TestDescribeErrorDNSFailure(t *testing.T) {
	// The live-network path (a name that fails to resolve) is covered
	// here: TUN-mode VPNs intercept outbound dials, making real-DNS
	// failures environment-dependent.
	dnsErr := &net.DNSError{Err: "no such host", Name: "keyline.invalid", IsNotFound: true}
	err := &net.OpError{Op: "dial", Net: "tcp", Err: dnsErr}
	msg := DescribeError(err, "keyline.invalid:6379")
	if !strings.Contains(msg, "could not reach") || !strings.Contains(msg, "no such host") {
		t.Fatalf("dns failure described as %q", msg)
	}
}

func TestCloseCancelsEverything(t *testing.T) {
	mr := miniredis.RunT(t)
	s := NewSession(testProfile(mr.Addr()), nil)

	if err := s.Connect(context.Background(), ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	s.Close()

	if s.Context().Err() == nil {
		t.Fatal("session context still alive after Close")
	}
	if s.Client() != nil {
		t.Fatal("client still set after Close")
	}
	status, _ := s.Status()
	if status != StatusDisconnected {
		t.Fatalf("status = %s", status)
	}
	// Closing twice is safe.
	s.Close()
}

func TestCloseDuringConnectAborts(t *testing.T) {
	// A port that hangs (no listener but a firewall-silent address is
	// hard to arrange portably); instead close the session while the
	// dial is in flight against a refused port and assert no panic.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	s := NewSession(testProfile(addr), nil)
	done := make(chan error, 1)
	go func() { done <- s.Connect(context.Background(), "") }()
	s.Close()
	select {
	case err := <-done:
		_ = err
	case <-time.After(8 * time.Second):
		t.Fatal("Connect did not return after Close")
	}
}

func TestConnectTwiceRejected(t *testing.T) {
	mr := miniredis.RunT(t)
	s := NewSession(testProfile(mr.Addr()), nil)
	defer s.Close()

	if err := s.Connect(context.Background(), ""); err != nil {
		t.Fatalf("first connect: %v", err)
	}
	if err := s.Connect(context.Background(), ""); err == nil {
		t.Fatal("second connect should fail")
	}
}

func TestOptionsValidation(t *testing.T) {
	if _, err := Options(store.Profile{Name: "empty"}, ""); err == nil {
		t.Fatal("expected an error for a profile with no address")
	}

	p := store.Profile{
		Name:  "tls",
		Addrs: []string{"redis.internal:6380"},
		TLS:   store.TLS{Enabled: true},
	}
	opts, err := Options(p, "pw")
	if err != nil {
		t.Fatalf("options: %v", err)
	}
	if opts.Addr != "redis.internal:6380" || opts.Password != "pw" || opts.Protocol != 3 {
		t.Fatalf("options mismatch: %+v", opts)
	}
	if opts.TLSConfig == nil || opts.TLSConfig.ServerName != "redis.internal" || opts.TLSConfig.InsecureSkipVerify {
		t.Fatalf("TLS config mismatch: %+v", opts.TLSConfig)
	}
}

func TestOptionsEmptyPasswordSendsNone(t *testing.T) {
	opts, err := Options(testProfile("127.0.0.1:6379"), "")
	if err != nil {
		t.Fatal(err)
	}
	if opts.Password != "" {
		t.Fatalf("password = %q, want empty", opts.Password)
	}
}

func TestTLSConfigTable(t *testing.T) {
	cases := []struct {
		name       string
		t          store.TLS
		addr       string
		wantNil    bool
		wantServer string
		wantSkip   bool
	}{
		{"off means nil", store.TLS{}, "h:1", true, "", false},
		{"explicit server name", store.TLS{Enabled: true, ServerName: "redis.internal"}, "other:1", false, "redis.internal", false},
		{"falls back to host", store.TLS{Enabled: true}, "redis.internal:6380", false, "redis.internal", false},
		{"skip verify passes through", store.TLS{Enabled: true, InsecureSkipVerify: true}, "h:1", false, "h", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := TLSConfig(tc.t, tc.addr)
			if tc.wantNil {
				if cfg != nil {
					t.Fatalf("config = %+v, want nil", cfg)
				}
				return
			}
			if cfg == nil {
				t.Fatal("config is nil")
			}
			if cfg.ServerName != tc.wantServer || cfg.InsecureSkipVerify != tc.wantSkip {
				t.Fatalf("config = %+v", cfg)
			}
			if cfg.MinVersion < minTLS12 {
				t.Fatalf("min version = %#x, want at least TLS 1.2", cfg.MinVersion)
			}
		})
	}
}

const minTLS12 = 0x0303

func TestDescribeError(t *testing.T) {
	if msg := DescribeError(nil, "a:1"); msg != "" {
		t.Fatalf("nil error described as %q", msg)
	}
	if msg := DescribeError(context.Canceled, "a:1"); msg != "canceled" {
		t.Fatalf("canceled described as %q", msg)
	}
	if msg := DescribeError(context.DeadlineExceeded, "a:1"); msg != "could not reach a:1: timed out" {
		t.Fatalf("deadline described as %q", msg)
	}
	// A refused dial is the most common failure in practice.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	_, dialErr := net.DialTimeout("tcp", addr, time.Second)
	if dialErr == nil {
		t.Fatal("expected a refused dial")
	}
	msg := DescribeError(dialErr, addr)
	if !strings.Contains(msg, "refused") || !strings.Contains(msg, addr) {
		t.Fatalf("refused described as %q", msg)
	}
	if msg := DescribeError(errors.New("mystery"), "a:1"); msg != "mystery" {
		t.Fatalf("unknown error described as %q", msg)
	}
}

func TestTestConnectionHappyPath(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := TestConnection(context.Background(), testProfile(mr.Addr()), ""); err != nil {
		t.Fatalf("test connection: %v", err)
	}
}

func TestTestConnectionAuthFailure(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.RequireAuth("real-password")
	err := TestConnection(context.Background(), testProfile(mr.Addr()), "wrong")
	if err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("err = %v, want the friendly auth message", err)
	}
}

func TestTestConnectionNoProfileAddress(t *testing.T) {
	err := TestConnection(context.Background(), store.Profile{Name: "empty"}, "")
	if err == nil || !strings.Contains(err.Error(), "no address") {
		t.Fatalf("err = %v", err)
	}
}
