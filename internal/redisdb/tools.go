package redisdb

// Tools (v0.3, Tech_Design §16): replication indicator, slow log,
// MEMORY summary and the explicit on-demand MEMORY USAGE scan, and
// dedicated-connection pub/sub. Nothing here runs on a timer; every call
// is driven by connect, refresh or an explicit user action. Slow-log
// commands and pub/sub payloads may contain sensitive values and are
// never logged.

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// --- replication -----------------------------------------------------------

// ReplicationInfo is the parsed INFO replication answer for the header
// chip. Available is false when the server denied or omitted INFO.
type ReplicationInfo struct {
	Available bool
	Role      string // "master" or "slave"
	Replicas  int
	Primary   string // host:port for replicas
	LinkUp    bool
	LinkKnown bool
}

// IsReplica reports whether this server is a replica.
func (r ReplicationInfo) IsReplica() bool { return r.Role == "slave" || r.Role == "replica" }

// RefreshReplication reads INFO replication into the session's cache.
func (s *Session) RefreshReplication(ctx context.Context) (ReplicationInfo, error) {
	client := s.Client()
	if client == nil {
		return ReplicationInfo{}, errors.New("the connection is closed")
	}
	info, err := client.Info(ctx, "replication").Result()
	if err != nil {
		s.mu.Lock()
		s.repl = ReplicationInfo{}
		s.replKnown = false
		s.mu.Unlock()
		return ReplicationInfo{}, errors.New(DescribeError(err, s.addr()))
	}
	r := ParseReplicationInfo(info)
	s.mu.Lock()
	s.repl = r
	s.replKnown = true
	s.mu.Unlock()
	return r, nil
}

// CachedReplication returns the last replication answer read on connect
// or refresh; ok is false before the first successful read.
func (s *Session) CachedReplication() (ReplicationInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repl, s.replKnown
}

// ParseReplicationInfo parses INFO replication text.
func ParseReplicationInfo(info string) ReplicationInfo {
	r := ReplicationInfo{Available: true}
	slavesField := -1
	slaveLines := map[string]struct{}{}
	host, port := "", ""
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "role":
			r.Role = strings.ToLower(v)
		case "connected_slaves":
			if n, err := strconv.Atoi(v); err == nil {
				slavesField = n
			}
		case "master_host":
			host = v
		case "master_port":
			port = v
		case "master_link_status":
			r.LinkKnown = true
			r.LinkUp = strings.EqualFold(v, "up")
		default:
			if strings.HasPrefix(k, "slave") && len(k) > 5 {
				if _, err := strconv.Atoi(k[5:]); err == nil {
					// Count slaveN lines when connected_slaves is absent.
					slaveLines[k[5:]] = struct{}{}
				}
			}
		}
	}
	if r.Role == "" {
		return ReplicationInfo{}
	}
	if slavesField >= 0 {
		r.Replicas = slavesField
	} else {
		r.Replicas = len(slaveLines)
	}
	if r.IsReplica() && host != "" {
		if port != "" {
			r.Primary = host + ":" + port
		} else {
			r.Primary = host
		}
	}
	return r
}

// --- slow log --------------------------------------------------------------

// SlowLogEntry is one SLOWLOG GET entry. Args may hold sensitive values:
// keep entries in memory only, never log or persist them.
type SlowLogEntry struct {
	ID         int64
	Timestamp  time.Time
	Duration   time.Duration
	ClientAddr string
	ClientName string
	Args       []string
}

// SlowLogConfig is the CONFIG GET slowlog-* pair; fields stay empty when
// CONFIG is denied.
type SlowLogConfig struct {
	ThresholdMS string
	MaxLen      string
	Available   bool
}

// SlowLog page + total length.
type SlowLogPage struct {
	Entries []SlowLogEntry
	Total   int64
	Config  SlowLogConfig
}

// SlowLog reads SLOWLOG LEN, SLOWLOG GET count, and the optional config.
func (s *Session) SlowLog(ctx context.Context, count int) (SlowLogPage, error) {
	client := s.Client()
	if client == nil {
		return SlowLogPage{}, errors.New("the connection is closed")
	}
	if count <= 0 {
		count = 128
	}
	raw, err := client.Do(ctx, "SLOWLOG", "GET", strconv.Itoa(count)).Result()
	if err != nil {
		return SlowLogPage{}, errors.New(DescribeError(err, s.addr()))
	}
	entries := parseSlowLog(raw)
	total, err := client.Do(ctx, "SLOWLOG", "LEN").Int64()
	if err != nil {
		total = int64(len(entries))
	}
	cfg := SlowLogConfig{}
	if reply, err := client.Do(ctx, "CONFIG", "GET", "slowlog-*").Result(); err == nil {
		m := asStringMap(reply)
		if len(m) > 0 {
			cfg.Available = true
			cfg.ThresholdMS = m["slowlog-log-slower-than"]
			cfg.MaxLen = m["slowlog-max-len"]
		}
	}
	return SlowLogPage{Entries: entries, Total: total, Config: cfg}, nil
}

// SlowLogReset clears the slow log (SLOWLOG RESET).
func (s *Session) SlowLogReset(ctx context.Context) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.Do(ctx, "SLOWLOG", "RESET").Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

func parseSlowLog(reply any) []SlowLogEntry {
	items, _ := asSlice(reply)
	out := make([]SlowLogEntry, 0, len(items))
	for _, raw := range items {
		parts, ok := asSlice(raw)
		if !ok || len(parts) < 4 {
			continue
		}
		e := SlowLogEntry{
			ID:       parseInt(asString(parts[0])),
			Duration: time.Duration(parseInt(asString(parts[2]))) * time.Microsecond,
		}
		if ts := parseInt(asString(parts[1])); ts > 0 {
			e.Timestamp = time.Unix(ts, 0)
		}
		if args, ok := asSlice(parts[3]); ok {
			for _, a := range args {
				e.Args = append(e.Args, asString(a))
			}
		}
		if len(parts) > 4 {
			if addr, ok := parts[4].(string); ok {
				e.ClientAddr = addr
			}
		}
		if len(parts) > 5 {
			if name, ok := parts[5].(string); ok {
				e.ClientName = name
			}
		}
		out = append(out, e)
	}
	return out
}

// --- memory ----------------------------------------------------------------

// MemoryInfo is the parsed INFO memory summary.
type MemoryInfo struct {
	Available          bool
	UsedMemory         int64
	MaxMemory          int64
	MaxMemoryPolicy    string
	FragmentationRatio float64
}

// MemoryInfo reads INFO memory and parses the summary fields.
func (s *Session) MemoryInfo(ctx context.Context) (MemoryInfo, error) {
	client := s.Client()
	if client == nil {
		return MemoryInfo{}, errors.New("the connection is closed")
	}
	info, err := client.Info(ctx, "memory").Result()
	if err != nil {
		return MemoryInfo{}, errors.New(DescribeError(err, s.addr()))
	}
	return ParseMemoryInfo(info), nil
}

// ParseMemoryInfo parses INFO memory text.
func ParseMemoryInfo(info string) MemoryInfo {
	m := MemoryInfo{Available: true}
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "used_memory":
			m.UsedMemory, _ = strconv.ParseInt(v, 10, 64)
		case "maxmemory":
			m.MaxMemory, _ = strconv.ParseInt(v, 10, 64)
		case "maxmemory_policy":
			m.MaxMemoryPolicy = v
		case "mem_fragmentation_ratio":
			m.FragmentationRatio, _ = strconv.ParseFloat(v, 64)
		}
	}
	if m.UsedMemory == 0 && m.MaxMemoryPolicy == "" && m.FragmentationRatio == 0 {
		return MemoryInfo{}
	}
	return m
}

// MemoryKeyUsage is one key's MEMORY USAGE row.
type MemoryKeyUsage struct {
	Key   string
	Type  string
	Bytes int64
}

// MemoryCollection is one key's element-count row.
type MemoryCollection struct {
	Key      string
	Type     string
	Elements int64
}

// MemoryScanResult is the explicit on-demand scan outcome. Partial is
// true when the key cap stopped the scan; MemoryUnsupported is true when
// the server refused MEMORY USAGE (collections still fill).
type MemoryScanResult struct {
	Keys                 []MemoryKeyUsage
	Collections          []MemoryCollection
	Scanned              int
	Total                int
	Partial              bool
	MemoryUnsupported    bool
	CollectionsSupported bool
}

// MemoryScanOptions bound the scan.
type MemoryScanOptions struct {
	DB    int
	Cap   int
	Chunk int
	// Progress is called from the scanning goroutine after each chunk.
	Progress func(scanned int)
}

// ScanMemory runs SCAN over the session's current database and pipelines
// MEMORY USAGE plus type size commands in chunks. It never starts on its
// own; the caller passes a cancelable context.
func (s *Session) ScanMemory(ctx context.Context, opts MemoryScanOptions) (MemoryScanResult, error) {
	client := s.Client()
	if client == nil {
		return MemoryScanResult{}, errors.New("the connection is closed")
	}
	if opts.DB >= 0 && opts.DB != s.DB() {
		// The scan is scoped to one logical database; use a short-lived
		// client on that DB instead of rebinding the session.
		s.mu.Lock()
		p, password := s.profile, s.password
		s.mu.Unlock()
		o, err := Options(p, password)
		if err != nil {
			return MemoryScanResult{}, err
		}
		o.DB = opts.DB
		o.DialTimeout = 5 * time.Second
		o.ReadTimeout = 30 * time.Second
		o.WriteTimeout = 10 * time.Second
		one := redis.NewClient(o)
		defer func() { _ = one.Close() }()
		client = one
	}
	if opts.Cap <= 0 {
		opts.Cap = 100000
	}
	if opts.Chunk <= 0 {
		opts.Chunk = 100
	}
	res := MemoryScanResult{CollectionsSupported: true}
	var keys []string
	var cursor uint64
	capMsg := false
	for {
		batch, next, err := client.Scan(ctx, cursor, "*", 1000).Result()
		if err != nil {
			return res, errors.New(DescribeError(err, s.addr()))
		}
		for _, k := range batch {
			if len(keys) >= opts.Cap {
				capMsg = true
				break
			}
			keys = append(keys, k)
		}
		cursor = next
		if cursor == 0 || capMsg {
			break
		}
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
	}
	res.Partial = capMsg
	res.Total = len(keys)

	for start := 0; start < len(keys); start += opts.Chunk {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		end := min(start+opts.Chunk, len(keys))
		chunk := keys[start:end]
		type pipeMeta struct {
			typ *redis.StatusCmd
			mem *redis.IntCmd
		}
		pipe := client.Pipeline()
		meta := make([]pipeMeta, len(chunk))
		for i, k := range chunk {
			meta[i].typ = pipe.Type(ctx, k)
			meta[i].mem = pipe.MemoryUsage(ctx, k)
		}
		_, _ = pipe.Exec(ctx)
		if ctx.Err() != nil {
			return res, ctx.Err()
		}

		types := make([]string, len(chunk))
		bytes := make([]int64, len(chunk))
		memOK := make([]bool, len(chunk))
		for i := range chunk {
			if t, err := meta[i].typ.Result(); err == nil {
				types[i] = s.DisplayType(t)
			}
			if b, err := meta[i].mem.Result(); err == nil && b >= 0 {
				bytes[i] = b
				memOK[i] = true
			} else if err != nil && !errors.Is(err, redis.Nil) {
				res.MemoryUnsupported = true
			}
		}

		// Size commands for collection types.
		type sizeMeta struct {
			cmd *redis.IntCmd
		}
		pipe = client.Pipeline()
		sizes := make([]sizeMeta, len(chunk))
		haveSize := make([]bool, len(chunk))
		for i, k := range chunk {
			typ := types[i]
			var cmd *redis.IntCmd
			switch typ {
			case "string":
				cmd = pipe.StrLen(ctx, k)
			case "hash":
				cmd = pipe.HLen(ctx, k)
			case "list":
				cmd = pipe.LLen(ctx, k)
			case "set":
				cmd = pipe.SCard(ctx, k)
			case "zset":
				cmd = pipe.ZCard(ctx, k)
			case "stream":
				cmd = pipe.XLen(ctx, k)
			default:
				continue
			}
			sizes[i] = sizeMeta{cmd: cmd}
			haveSize[i] = true
		}
		if anyTrue(haveSize) {
			_, _ = pipe.Exec(ctx)
		}
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		for i, k := range chunk {
			typ := types[i]
			if typ == "" {
				continue
			}
			if memOK[i] {
				res.Keys = append(res.Keys, MemoryKeyUsage{Key: k, Type: typ, Bytes: bytes[i]})
			}
			if haveSize[i] {
				if n, err := sizes[i].cmd.Result(); err == nil {
					switch typ {
					case "string", "hash", "list", "set", "zset", "stream":
						res.Collections = append(res.Collections, MemoryCollection{Key: k, Type: typ, Elements: n})
					}
				}
			}
		}
		res.Scanned = end
		if opts.Progress != nil {
			opts.Progress(res.Scanned)
		}
	}

	sort.SliceStable(res.Keys, func(i, j int) bool {
		if res.Keys[i].Bytes != res.Keys[j].Bytes {
			return res.Keys[i].Bytes > res.Keys[j].Bytes
		}
		return res.Keys[i].Key < res.Keys[j].Key
	})
	if len(res.Keys) > 100 {
		res.Keys = res.Keys[:100]
	}
	sort.SliceStable(res.Collections, func(i, j int) bool {
		if res.Collections[i].Elements != res.Collections[j].Elements {
			return res.Collections[i].Elements > res.Collections[j].Elements
		}
		return res.Collections[i].Key < res.Collections[j].Key
	})
	if len(res.Collections) > 100 {
		res.Collections = res.Collections[:100]
	}
	return res, nil
}

func anyTrue(b []bool) bool {
	for _, v := range b {
		if v {
			return true
		}
	}
	return false
}

// isUnsupportedErr recognizes an unknown command/unsupported error.
func isUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unknown command") || strings.Contains(msg, "unsupported") || strings.Contains(msg, "not supported")
}

// --- pub/sub ---------------------------------------------------------------

// PubSubMessage is one delivered message or pmessage.
type PubSubMessage struct {
	Kind    string // "message" or "pmessage"
	Channel string
	Pattern string
	Payload string
	At      time.Time
}

// Subscriber is a dedicated subscription connection. Closing it
// unsubscribes and closes the connection; there is no auto-reconnect.
type Subscriber struct {
	client   *redis.Client
	pubsub   *redis.PubSub
	cancel   context.CancelFunc
	done     chan struct{}
	once     sync.Once
	connOnce sync.Once
}

// Subscribe opens a dedicated connection with the session's profile
// options and password, subscribes to the exact channels and patterns,
// and delivers messages to onMessage from a goroutine until the context
// is canceled, the connection drops, or Close is called. onError receives
// a described error when the connection drops.
func (s *Session) Subscribe(ctx context.Context, channels, patterns []string, onMessage func(PubSubMessage), onError func(string)) (*Subscriber, error) {
	if len(channels) == 0 && len(patterns) == 0 {
		return nil, errors.New("enter a channel or pattern to subscribe to")
	}
	s.mu.Lock()
	p, password := s.profile, s.password
	s.mu.Unlock()
	opts, err := Options(p, password)
	if err != nil {
		return nil, err
	}
	opts.DialTimeout = 5 * time.Second
	opts.ReadTimeout = 0 // subscriptions stay idle
	opts.WriteTimeout = 5 * time.Second
	client := redis.NewClient(opts)
	dialCtx, cancelDial := context.WithTimeout(ctx, 5*time.Second)
	defer cancelDial()
	if err := client.Ping(dialCtx).Err(); err != nil {
		_ = client.Close()
		return nil, errors.New(DescribeError(err, opts.Addr))
	}
	pubsub := client.Subscribe(dialCtx, channels...)
	if len(patterns) > 0 {
		if err := pubsub.PSubscribe(dialCtx, patterns...); err != nil {
			_ = pubsub.Close()
			_ = client.Close()
			return nil, errors.New(DescribeError(err, opts.Addr))
		}
	}
	// Wait for the subscription confirmation so a denied/broken subscribe
	// reports inline instead of silently.
	if _, err := pubsub.Receive(dialCtx); err != nil {
		_ = pubsub.Close()
		_ = client.Close()
		return nil, errors.New(DescribeError(err, opts.Addr))
	}

	subCtx, cancel := context.WithCancel(ctx)
	sub := &Subscriber{client: client, pubsub: pubsub, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(sub.done)
		for {
			msg, err := pubsub.ReceiveMessage(subCtx)
			if err != nil {
				// The connection dropped or was closed: close our own
				// resources here (no auto-reconnect) and report unless
				// this was a deliberate Close.
				sub.closeConnection(false)
				if subCtx.Err() == nil && onError != nil {
					onError(DescribeError(err, opts.Addr))
				}
				return
			}
			if onMessage != nil {
				kind := "message"
				if msg.Pattern != "" {
					kind = "pmessage"
				}
				onMessage(PubSubMessage{
					Kind:    kind,
					Channel: msg.Channel,
					Pattern: msg.Pattern,
					Payload: msg.Payload,
					At:      time.Now(),
				})
			}
		}
	}()
	return sub, nil
}

// Close unsubscribes and closes the subscriber connection. Safe to call
// more than once.
func (sub *Subscriber) Close() {
	if sub == nil {
		return
	}
	sub.once.Do(func() {
		sub.cancel()
		sub.closeConnection(true)
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		select {
		case <-sub.done:
		case <-closeCtx.Done():
		}
		cancel()
	})
}

// closeConnection releases the dedicated connection once; unsubscribe is
// skipped when the connection already failed.
func (sub *Subscriber) closeConnection(unsubscribe bool) {
	sub.connOnce.Do(func() {
		if unsubscribe {
			unsubCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = sub.pubsub.Unsubscribe(unsubCtx)
			cancel()
		}
		_ = sub.pubsub.Close()
		_ = sub.client.Close()
	})
}

// Done closes when the subscriber goroutine exits.
func (sub *Subscriber) Done() <-chan struct{} { return sub.done }

// Publish sends a message on the main client and reports how many
// subscribers received it.
func (s *Session) Publish(ctx context.Context, channel, payload string) (int64, error) {
	client := s.Client()
	if client == nil {
		return 0, errors.New("the connection is closed")
	}
	n, err := client.Publish(ctx, channel, payload).Result()
	if err != nil {
		return 0, errors.New(DescribeError(err, s.addr()))
	}
	return n, nil
}
