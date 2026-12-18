package redisdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// InspectorWindowSize bounds one load of a value window (Tech_Design §6,
// Appendix A: 500 elements).
const InspectorWindowSize = 500

// maxScanHops caps a HSCAN/SSCAN/ZSCAN page loop: COUNT is a hint, so a
// pathological server could keep answering tiny pages; ten hops of 500
// is plenty for a 500-element window.
const maxScanHops = 10

// HashEntry is one field of a hash window.
type HashEntry struct {
	Field string
	Value string
}

// ListEntry is one element of a list window; Index is the element's
// absolute position in the list, not the window's.
type ListEntry struct {
	Index int
	Value string
}

// ZSetEntry is one member of a sorted-set window.
type ZSetEntry struct {
	Member string
	Score  float64
}

// ValueMeta is the inspector header's data for one key, from one
// pipeline: TYPE, the type's size, PTTL, OBJECT ENCODING, and MEMORY
// USAGE when the server supports it.
type ValueMeta struct {
	Type        string        // "none" for a missing key
	Total       int64         // STRLEN / HLEN / LLEN / SCARD / ZCARD / XLEN
	Encoding    string        // "" when the server does not support OBJECT ENCODING
	MemoryUsage int64         // bytes; -1 when the server does not support MEMORY USAGE
	TTL         time.Duration // remaining, millisecond precision
	TTLKnown    bool
	NoExpiry    bool // the key persists
	Missing     bool // TYPE answered none
}

// ValueWindow is one loaded window of a key's value (Tech_Design §6).
// Exactly one collection holds data, per Type. Hash, set and sorted set
// window by cursor (HasMore while Cursor is nonzero); list windows by
// offset from the head.
type ValueWindow struct {
	Type    string
	String  string
	Hash    []HashEntry
	List    []ListEntry
	Set     []string
	ZSet    []ZSetEntry
	Total   int64  // size at load time, same command as ValueMeta
	Cursor  uint64 // next HSCAN/SSCAN/ZSCAN cursor; 0 = exhausted
	Offset  int    // list: the next index to load
	HasMore bool
}

// LoadMeta reports one key's header metadata. The size, PTTL and
// OBJECT ENCODING go out as one pipeline; MEMORY USAGE rides separately
// so an unsupported server degrades it to -1 without failing the rest.
// Types sizeCmd does not know report Total -1 and still get TTL and
// encoding, so a module type shows its header even though its value
// cannot load.
func (s *Session) LoadMeta(ctx context.Context, key string) (ValueMeta, error) {
	client := s.Client()
	if client == nil {
		return ValueMeta{}, errors.New("the connection is closed")
	}

	typ, err := client.Type(ctx, key).Result()
	if err != nil {
		return ValueMeta{}, errors.New(DescribeError(err, s.addr()))
	}
	typ = s.DisplayType(typ)
	meta := ValueMeta{Type: typ, MemoryUsage: -1, Total: -1}
	if typ == "none" {
		meta.Missing = true
		return meta, nil
	}

	pipe := client.Pipeline()
	var count *redis.IntCmd
	if countFn := sizeCmd(ctx, key, typ); countFn != nil {
		count = countFn(pipe)
	}
	pttl := pipe.PTTL(ctx, key)
	enc := pipe.ObjectEncoding(ctx, key)
	_, _ = pipe.Exec(ctx) // per-command errors below tell the real story

	if count != nil {
		total, err := count.Result()
		if err != nil {
			return ValueMeta{}, errors.New(DescribeError(err, s.addr()))
		}
		meta.Total = total
	}
	if d, err := pttl.Result(); err == nil {
		meta.TTLKnown = true
		switch d {
		case -1:
			meta.NoExpiry = true
		case -2:
			meta.Missing = true
		default:
			meta.TTL = d
		}
	}
	if e, err := enc.Result(); err == nil {
		meta.Encoding = e
	}

	// Optional: older servers answer MEMORY USAGE with an unknown-command
	// error, which only costs this field.
	if mem, err := client.MemoryUsage(ctx, key).Result(); err == nil {
		meta.MemoryUsage = mem
	}
	return meta, nil
}

// sizeCmd builds the type's size command for a pipeline.
func sizeCmd(ctx context.Context, key, typ string) func(redis.Pipeliner) *redis.IntCmd {
	switch typ {
	case "string":
		return func(p redis.Pipeliner) *redis.IntCmd { return p.StrLen(ctx, key) }
	case "hash":
		return func(p redis.Pipeliner) *redis.IntCmd { return p.HLen(ctx, key) }
	case "list":
		return func(p redis.Pipeliner) *redis.IntCmd { return p.LLen(ctx, key) }
	case "set":
		return func(p redis.Pipeliner) *redis.IntCmd { return p.SCard(ctx, key) }
	case "zset":
		return func(p redis.Pipeliner) *redis.IntCmd { return p.ZCard(ctx, key) }
	case "stream":
		return func(p redis.Pipeliner) *redis.IntCmd { return p.XLen(ctx, key) }
	default:
		return nil
	}
}

// LoadWindow loads one window of the key's value. Hash, set and sorted
// set resume from the window's cursor; lists resume from its offset.
// Sorted-set windows come back sorted by score ascending (Tech_Design
// §6); scan orders are hash order and stay authoritative for pagination.
func (s *Session) LoadWindow(ctx context.Context, key, typ string, cursor uint64, offset int) (ValueWindow, error) {
	client := s.Client()
	if client == nil {
		return ValueWindow{}, errors.New("the connection is closed")
	}
	w := ValueWindow{Type: typ}
	var err error
	switch typ {
	case "string":
		w.String, err = client.Get(ctx, key).Result()
		if errors.Is(err, redis.Nil) {
			err = nil
		}
	case "hash":
		w.Hash, w.Cursor, w.HasMore, err = scanHashPage(ctx, client, key, cursor)
		if err == nil {
			w.Total, err = client.HLen(ctx, key).Result()
		}
	case "list":
		w.Total, err = client.LLen(ctx, key).Result()
		if err == nil {
			start := int64(offset)
			stop := start + int64(InspectorWindowSize) - 1
			var vals []string
			vals, err = client.LRange(ctx, key, start, stop).Result()
			for i, v := range vals {
				w.List = append(w.List, ListEntry{Index: offset + i, Value: v})
			}
			w.Offset = offset + len(vals)
			w.HasMore = int64(w.Offset) < w.Total
		}
	case "set":
		w.Set, w.Cursor, w.HasMore, err = scanSetPage(ctx, client, key, cursor)
		if err == nil {
			w.Total, err = client.SCard(ctx, key).Result()
		}
	case "zset":
		w.ZSet, w.Cursor, w.HasMore, err = scanZSetPage(ctx, client, key, cursor)
		if err == nil {
			w.Total, err = client.ZCard(ctx, key).Result()
		}
	case "stream":
		w.Total, err = client.XLen(ctx, key).Result()
	case "json":
		w.String, err = s.LoadJSON(ctx, key)
	default:
		err = fmt.Errorf("cannot edit values of type %s", typ)
	}
	if err != nil {
		return ValueWindow{}, errors.New(DescribeError(err, s.addr()))
	}
	return w, nil
}

// --- value edits -------------------------------------------------------

// SetString saves a string value, keeping the key's TTL (Tech_Design §6:
// SET … KEEPTTL; TTL is editable explicitly).
func (s *Session) SetString(ctx context.Context, key, value string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.Set(ctx, key, value, redis.KeepTTL).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// HSetField adds or updates one hash field.
func (s *Session) HSetField(ctx context.Context, key, field, value string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.HSet(ctx, key, field, value).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// HDelField removes hash fields. Deleting a field the server does not
// have is not an error.
func (s *Session) HDelFields(ctx context.Context, key string, fields ...string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.HDel(ctx, key, fields...).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// ListSet edits one element by index (LSET). An out-of-range index is
// an error the UI shows inline.
func (s *Session) ListSet(ctx context.Context, key string, index int64, value string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.LSet(ctx, key, index, value).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// ListPush pushes a value to the head (left) or tail (right) of a list.
func (s *Session) ListPush(ctx context.Context, key, value string, head bool) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	var err error
	if head {
		err = client.LPush(ctx, key, value).Err()
	} else {
		err = client.RPush(ctx, key, value).Err()
	}
	if err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// ListPop pops the head (left) or tail (right) element. Popping an
// empty list is not an error.
func (s *Session) ListPop(ctx context.Context, key string, head bool) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	var err error
	if head {
		err = client.LPop(ctx, key).Err()
	} else {
		err = client.RPop(ctx, key).Err()
	}
	if err != nil && !errors.Is(err, redis.Nil) {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// ListRemove removes the first occurrence of value from the head
// (LREM key 1 value).
func (s *Session) ListRemove(ctx context.Context, key, value string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.LRem(ctx, key, 1, value).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// SetAdd adds members to a set.
func (s *Session) SetAdd(ctx context.Context, key string, members ...string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.SAdd(ctx, key, members).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// SetRemove removes members from a set.
func (s *Session) SetRemove(ctx context.Context, key string, members ...string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.SRem(ctx, key, members).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// ZSetAdd adds a member or updates its score (ZADD).
func (s *Session) ZSetAdd(ctx context.Context, key, member string, score float64) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.ZAdd(ctx, key, redis.Z{Score: score, Member: member}).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// ZSetRemove removes members from a sorted set.
func (s *Session) ZSetRemove(ctx context.Context, key string, members ...string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.ZRem(ctx, key, members).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// --- key operations ----------------------------------------------------

// KeyExists reports whether the key exists (the create flow's collision
// check; RENAME itself would silently overwrite).
func (s *Session) KeyExists(ctx context.Context, key string) (bool, error) {
	client := s.Client()
	if client == nil {
		return false, errors.New("the connection is closed")
	}
	n, err := client.Exists(ctx, key).Result()
	if err != nil {
		return false, errors.New(DescribeError(err, s.addr()))
	}
	return n > 0, nil
}

// RenameKey renames a key after checking the target name is free
// (Tech_Design §6). A missing source is an error.
func (s *Session) RenameKey(ctx context.Context, from, to string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	exists, err := client.Exists(ctx, to).Result()
	if err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	if exists > 0 {
		return fmt.Errorf("a key named %q already exists", to)
	}
	if err := client.Rename(ctx, from, to).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// DeleteKey removes the key with UNLINK (ADR 0005: async free by
// default). Deleting a missing key is not an error.
func (s *Session) DeleteKey(ctx context.Context, key string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.Unlink(ctx, key).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// ExpireKey sets the key's remaining time to live.
func (s *Session) ExpireKey(ctx context.Context, key string, ttl time.Duration) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	ok, err := client.Expire(ctx, key, ttl).Result()
	if err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	if !ok {
		return fmt.Errorf("key %q no longer exists", key)
	}
	return nil
}

// PersistKey removes the key's time to live.
func (s *Session) PersistKey(ctx context.Context, key string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if err := client.Persist(ctx, key).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// CreateKey atomically creates a key with a type-specific starting entry
// (v0.2 create-key flow). a is the string value, hash field, list item,
// set member or zset member; b is the hash value or zset score. ttl > 0
// sets an expiry on the new key. An existing key is refused rather than
// overwritten.
func (s *Session) CreateKey(ctx context.Context, key, typ, a, b string, ttl time.Duration) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	exists, err := client.Exists(ctx, key).Result()
	if err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	if exists > 0 {
		return fmt.Errorf("a key named %q already exists", key)
	}
	switch typ {
	case "string":
		err = client.Set(ctx, key, a, 0).Err()
	case "hash":
		err = client.HSet(ctx, key, a, b).Err()
	case "list":
		err = client.RPush(ctx, key, a).Err()
	case "set":
		err = client.SAdd(ctx, key, a).Err()
	case "zset":
		score, perr := strconv.ParseFloat(b, 64)
		if perr != nil {
			return errors.New("the score must be a number, like 3.5 or -2")
		}
		err = client.ZAdd(ctx, key, redis.Z{Score: score, Member: a}).Err()
	case "stream":
		if a == "" {
			return errors.New("enter a field name")
		}
		err = client.XAdd(ctx, &redis.XAddArgs{Stream: key, ID: "*", Values: []any{a, b}}).Err()
	case "json":
		if a == "" {
			a = "{}"
		}
		if !json.Valid([]byte(a)) {
			return errors.New("the value is not valid JSON")
		}
		err = client.Do(ctx, "JSON.SET", key, "$", a).Err()
	default:
		return fmt.Errorf("cannot create a key of type %s", typ)
	}
	if err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	if ttl > 0 {
		if err := client.Expire(ctx, key, ttl).Err(); err != nil {
			return errors.New(DescribeError(err, s.addr()))
		}
	}
	return nil
}

// bulkChunk bounds the number of commands in one bulk pipeline.
const bulkChunk = 200

// DeleteKeys unlinks keys in pipelined chunks and returns how many were
// removed plus the first error, if any.
func (s *Session) DeleteKeys(ctx context.Context, keys []string) (int, error) {
	client := s.Client()
	if client == nil {
		return 0, errors.New("the connection is closed")
	}
	done := 0
	var firstErr error
	for start := 0; start < len(keys); start += bulkChunk {
		end := min(start+bulkChunk, len(keys))
		chunk := keys[start:end]
		pipe := client.Pipeline()
		cmds := make([]*redis.IntCmd, len(chunk))
		for i, k := range chunk {
			cmds[i] = pipe.Unlink(ctx, k)
		}
		_, _ = pipe.Exec(ctx)
		for _, cmd := range cmds {
			n, err := cmd.Result()
			if err != nil {
				if firstErr == nil {
					firstErr = errors.New(DescribeError(err, s.addr()))
				}
				continue
			}
			if n > 0 {
				done++
			}
		}
	}
	return done, firstErr
}

// ExpireKeys sets a TTL on keys in pipelined chunks and returns how many
// keys got the TTL plus the first error (including keys that vanished).
func (s *Session) ExpireKeys(ctx context.Context, keys []string, ttl time.Duration) (int, error) {
	client := s.Client()
	if client == nil {
		return 0, errors.New("the connection is closed")
	}
	done := 0
	var firstErr error
	for start := 0; start < len(keys); start += bulkChunk {
		end := min(start+bulkChunk, len(keys))
		chunk := keys[start:end]
		pipe := client.Pipeline()
		cmds := make([]*redis.BoolCmd, len(chunk))
		for i, k := range chunk {
			cmds[i] = pipe.Expire(ctx, k, ttl)
		}
		_, _ = pipe.Exec(ctx)
		for i, cmd := range cmds {
			ok, err := cmd.Result()
			if err != nil {
				if firstErr == nil {
					firstErr = errors.New(DescribeError(err, s.addr()))
				}
				continue
			}
			if !ok {
				if firstErr == nil {
					firstErr = fmt.Errorf("key %q no longer exists", chunk[i])
				}
				continue
			}
			done++
		}
	}
	return done, firstErr
}

// PersistKeys clears the TTL on keys in pipelined chunks and returns how
// many keys were updated plus the first error.
func (s *Session) PersistKeys(ctx context.Context, keys []string) (int, error) {
	client := s.Client()
	if client == nil {
		return 0, errors.New("the connection is closed")
	}
	done := 0
	var firstErr error
	for start := 0; start < len(keys); start += bulkChunk {
		end := min(start+bulkChunk, len(keys))
		chunk := keys[start:end]
		pipe := client.Pipeline()
		cmds := make([]*redis.BoolCmd, len(chunk))
		for i, k := range chunk {
			cmds[i] = pipe.Persist(ctx, k)
		}
		_, _ = pipe.Exec(ctx)
		for _, cmd := range cmds {
			ok, err := cmd.Result()
			if err != nil {
				if firstErr == nil {
					firstErr = errors.New(DescribeError(err, s.addr()))
				}
				continue
			}
			if ok {
				done++
			}
		}
	}
	return done, firstErr
}

// pairs splits HSCAN's flat [field, value, …] reply into pairs.
func pairs(flat []string) [][]string {
	out := make([][]string, 0, len(flat)/2)
	for i := 0; i+1 < len(flat); i += 2 {
		out = append(out, []string{flat[i], flat[i+1]})
	}
	return out
}

// scanHashPage pages one HSCAN iteration into hash entries, accumulating
// up to a window or cursor exhaustion, whichever first.
func scanHashPage(ctx context.Context, client *redis.Client, key string, cursor uint64) ([]HashEntry, uint64, bool, error) {
	var entries []HashEntry
	for hop := 0; hop < maxScanHops; hop++ {
		fields, next, err := client.HScan(ctx, key, cursor, "", InspectorWindowSize).Result()
		if err != nil {
			return nil, 0, false, err
		}
		for _, p := range pairs(fields) {
			entries = append(entries, HashEntry{Field: p[0], Value: p[1]})
		}
		cursor = next
		if next == 0 || len(entries) >= InspectorWindowSize {
			break
		}
	}
	return entries, cursor, cursor != 0, nil
}

// scanSetPage pages one SSCAN iteration into members.
func scanSetPage(ctx context.Context, client *redis.Client, key string, cursor uint64) ([]string, uint64, bool, error) {
	var members []string
	for hop := 0; hop < maxScanHops; hop++ {
		reply, next, err := client.SScan(ctx, key, cursor, "", InspectorWindowSize).Result()
		if err != nil {
			return nil, 0, false, err
		}
		members = append(members, reply...)
		cursor = next
		if next == 0 || len(members) >= InspectorWindowSize {
			break
		}
	}
	return members, cursor, cursor != 0, nil
}

// scanZSetPage pages one ZSCAN iteration into member/score entries.
func scanZSetPage(ctx context.Context, client *redis.Client, key string, cursor uint64) ([]ZSetEntry, uint64, bool, error) {
	var entries []ZSetEntry
	for hop := 0; hop < maxScanHops; hop++ {
		flat, next, err := client.ZScan(ctx, key, cursor, "", InspectorWindowSize).Result()
		if err != nil {
			return nil, 0, false, err
		}
		for i := 0; i+1 < len(flat); i += 2 {
			score, err := strconv.ParseFloat(flat[i+1], 64)
			if err != nil {
				return nil, 0, false, fmt.Errorf("member %q has unreadable score %q", flat[i], flat[i+1])
			}
			entries = append(entries, ZSetEntry{Member: flat[i], Score: score})
		}
		cursor = next
		if next == 0 || len(entries) >= InspectorWindowSize {
			break
		}
	}
	// Display sorts by score; the scan cursor stays authoritative for
	// load-more (Tech_Design §15).
	for i := 1; i < len(entries); i++ {
		for j := i; j > 0 && entries[j].Score < entries[j-1].Score; j-- {
			entries[j], entries[j-1] = entries[j-1], entries[j]
		}
	}
	return entries, cursor, cursor != 0, nil
}
