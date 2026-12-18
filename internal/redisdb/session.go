// Package redisdb is the only package that imports go-redis (ADR 0003):
// one Session per open profile owns the client, the root context that
// cancels every action under it, and the error vocabulary the UI shows.
// Views never build their own connections.
package redisdb

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/barats/keyline/internal/store"
	"github.com/redis/go-redis/v9"
)

// Status is a session's connection state, shown as the sidebar dot.
type Status int

const (
	StatusDisconnected Status = iota
	StatusConnecting
	StatusConnected
	StatusError
)

func (s Status) String() string {
	switch s {
	case StatusConnecting:
		return "connecting"
	case StatusConnected:
		return "connected"
	case StatusError:
		return "error"
	default:
		return "disconnected"
	}
}

// Logger receives connection events. Secrets never pass through it (ADR 0002).
type Logger interface {
	Logf(format string, args ...any)
}

// Session owns one open profile's connection. Actions derive their context
// from Session.Context; closing or replacing the session cancels them all.
type Session struct {
	profile store.Profile

	mu       sync.Mutex
	client   *redis.Client
	ctx      context.Context
	cancel   context.CancelFunc
	status   Status
	lastErr  string
	password string // retained for RebindDB; never leaves the package
	db       int    // the client's current logical database
	onChange func(Status, string)

	// v0.3 per-connection caches: replication read on connect/refresh,
	// RedisJSON capability probed once (0 unknown, 1 present, 2 absent).
	repl      ReplicationInfo
	replKnown bool
	jsonProbe int
}

// NewSession makes a session for the profile, initially disconnected.
// onChange, when set, reports every status change; it is called from the
// goroutines driving the session, so it must marshal changes to the UI
// itself (Context.Post in the caller).
func NewSession(p store.Profile, onChange func(Status, string)) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{
		profile:  p,
		ctx:      ctx,
		cancel:   cancel,
		status:   StatusDisconnected,
		onChange: onChange,
	}
}

// Context returns the session's root context. Actions started with it are
// canceled by Close.
func (s *Session) Context() context.Context { return s.ctx }

// Status returns the current status and last error.
func (s *Session) Status() (Status, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status, s.lastErr
}

// Client returns the live client; it is nil until Connect succeeds.
func (s *Session) Client() *redis.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// Options builds the go-redis options for the profile and resolved password.
func Options(p store.Profile, password string) (*redis.Options, error) {
	addr := ""
	for _, a := range p.Addrs {
		if a != "" {
			addr = a
			break
		}
	}
	if addr == "" {
		return nil, fmt.Errorf("profile %q has no address", p.Name)
	}
	return &redis.Options{
		Addr:      addr,
		Username:  p.Username,
		Password:  password,
		DB:        p.DB,
		Protocol:  3,
		TLSConfig: TLSConfig(p.TLS, addr),
	}, nil
}

// Connect dials the profile and pings it. It returns nil once the session
// is usable. The dial shares the session context, so a Close during the
// attempt aborts it.
func (s *Session) Connect(ctx context.Context, password string) error {
	s.mu.Lock()
	if s.client != nil {
		s.mu.Unlock()
		return errors.New("session is already connected")
	}
	p := s.profile
	opts, err := Options(p, password)
	if err != nil {
		s.mu.Unlock()
		s.setStatus(StatusError, err.Error())
		return err
	}
	// Keep the dial responsive: the default 5s dial timeout plus a read
	// timeout bounds the whole attempt when the host is unreachable.
	opts.DialTimeout = 5 * time.Second
	opts.ReadTimeout = 5 * time.Second
	opts.WriteTimeout = 5 * time.Second
	s.mu.Unlock()

	s.setStatus(StatusConnecting, "")
	addr := opts.Addr

	dialCtx, dialCancel := context.WithCancel(ctx)
	defer dialCancel()
	client := redis.NewClient(opts)
	if err := client.Ping(dialCtx).Err(); err != nil {
		_ = client.Close()
		msg := DescribeError(err, addr)
		s.setStatus(StatusError, msg)
		return errors.New(msg)
	}

	s.mu.Lock()
	s.client = client
	s.password = password
	s.db = opts.DB
	s.repl = ReplicationInfo{}
	s.replKnown = false
	s.jsonProbe = 0
	s.mu.Unlock()
	s.setStatus(StatusConnected, "")
	return nil
}

// DB returns the client's current logical database.
func (s *Session) DB() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db
}

// Close cancels the session's context and closes the client, whatever the
// status was. It is safe to call more than once.
func (s *Session) Close() {
	s.mu.Lock()
	client := s.client
	s.client = nil
	s.password = ""
	s.repl = ReplicationInfo{}
	s.replKnown = false
	s.jsonProbe = 0
	s.cancel()
	s.mu.Unlock()

	if client != nil {
		_ = client.Close()
	}
	s.setStatus(StatusDisconnected, "")
}

// addr returns the profile's first address, for error messages.
func (s *Session) addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.profile
	for _, a := range p.Addrs {
		if a != "" {
			return a
		}
	}
	return "(no address)"
}

// RebindDB rebuilds the client against another logical database,
// returning the session to StatusConnected when it succeeds. In-flight
// calls on the old client fail; the caller restarts the browser after it.
func (s *Session) RebindDB(db int) error {
	s.mu.Lock()
	client, password, p := s.client, s.password, s.profile
	s.mu.Unlock()
	if client == nil {
		return errors.New("session is not connected")
	}

	opts, err := Options(p, password)
	if err != nil {
		return err
	}
	opts.DB = db
	opts.DialTimeout = 5 * time.Second
	opts.ReadTimeout = 5 * time.Second
	opts.WriteTimeout = 5 * time.Second

	next := redis.NewClient(opts)
	pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := next.Ping(pingCtx).Err(); err != nil {
		_ = next.Close()
		return errors.New(DescribeError(err, opts.Addr))
	}

	s.mu.Lock()
	old := s.client
	s.client = next
	s.db = db
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (s *Session) setStatus(status Status, lastErr string) {
	s.mu.Lock()
	s.status = status
	s.lastErr = lastErr
	onChange := s.onChange
	s.mu.Unlock()
	if onChange != nil {
		onChange(status, lastErr)
	}
}

// TestConnection dials a profile without keeping a session, for the
// connection editor's Test Connection button. The error is already in
// DescribeError form.
func TestConnection(ctx context.Context, p store.Profile, password string) error {
	opts, err := Options(p, password)
	if err != nil {
		return err
	}
	opts.DialTimeout = 5 * time.Second
	opts.ReadTimeout = 5 * time.Second
	opts.WriteTimeout = 5 * time.Second

	client := redis.NewClient(opts)
	defer func() { _ = client.Close() }()
	if err := client.Ping(ctx).Err(); err != nil {
		return errors.New(DescribeError(err, opts.Addr))
	}
	return nil
}

// Do runs one arbitrary command against the session's connection and
// returns the raw reply. The console uses it behind the dangerous-
// command gate; callers format the reply for display.
func (s *Session) Do(ctx context.Context, args ...any) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("empty command")
	}
	return s.Client().Do(ctx, args...).Result()
}

// DBSizes reports DBSIZE for each requested logical database, dialing a
// short-lived client per database with the session's own options and
// credentials. The tree's DB nodes show these counts; fetching runs off
// the UI thread and caches in the caller. Cluster servers have one
// keyspace: the session's own database answers for every index.
func (s *Session) DBSizes(ctx context.Context, dbs []int) (map[int]int64, error) {
	s.mu.Lock()
	client, password, p := s.client, s.password, s.profile
	s.mu.Unlock()
	if client == nil {
		return nil, errors.New("session is not connected")
	}
	cluster := p.Mode == store.ModeCluster
	sizes := make([]int64, len(dbs))
	errs := make([]error, len(dbs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, db := range dbs {
		if cluster {
			// SELECT does not exist in cluster mode; the one keyspace
			// answers through the live client.
			n, err := client.DBSize(ctx).Result()
			if err != nil {
				errs[i] = err
				continue
			}
			sizes[i] = n
			continue
		}
		wg.Add(1)
		go func(i, db int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			opts, err := Options(p, password)
			if err != nil {
				errs[i] = err
				return
			}
			opts.DB = db
			opts.DialTimeout = 3 * time.Second
			opts.ReadTimeout = 3 * time.Second
			one := redis.NewClient(opts)
			defer func() { _ = one.Close() }()
			n, err := one.DBSize(ctx).Result()
			if err != nil {
				errs[i] = err
				return
			}
			sizes[i] = n
		}(i, db)
	}
	wg.Wait()
	out := make(map[int]int64, len(dbs))
	for i, db := range dbs {
		if errs[i] == nil {
			out[db] = sizes[i]
		}
	}
	for _, err := range errs {
		if err != nil {
			return out, err
		}
	}
	return out, nil
}
