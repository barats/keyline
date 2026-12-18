package redisdb

// Streams (v0.3, Tech_Design §6/§16): newest-first entry windows, entry
// add/delete/trim, and consumer group inspection and actions. Every call
// derives from the session context and returns DescribeError text.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// StreamWindowSize is one stream page: 100 entries, newest first.
const StreamWindowSize = 100

// StreamEntry is one stream entry with its ID and field/value pairs.
type StreamEntry struct {
	ID     string
	Fields []HashEntry
}

// StreamWindow is one newest-first page of a stream. Cursor is the oldest
// loaded ID; pass it as beforeID to load the next older page.
type StreamWindow struct {
	Entries []StreamEntry
	Total   int64
	HasMore bool
	Cursor  string
}

// StreamGroup is one row of XINFO GROUPS. HasEntriesRead and HasLag stay
// false when the server does not report the field.
type StreamGroup struct {
	Name            string
	Consumers       int64
	Pending         int64
	LastDeliveredID string
	EntriesRead     int64
	HasEntriesRead  bool
	Lag             int64
	HasLag          bool
}

// StreamConsumer is one row of XINFO CONSUMERS.
type StreamConsumer struct {
	Name        string
	Pending     int64
	Idle        time.Duration
	HasIdle     bool
	Inactive    time.Duration
	HasInactive bool
}

// PendingConsumer is one consumer's share of a group's pending list.
type PendingConsumer struct {
	Name  string
	Count int64
}

// StreamPendingSummary is the group-level XPENDING reply.
type StreamPendingSummary struct {
	Count     int64
	Lower     string
	Higher    string
	Consumers []PendingConsumer
}

// StreamPendingEntry is one pending message.
type StreamPendingEntry struct {
	ID            string
	Consumer      string
	Idle          time.Duration
	DeliveryCount int64
}

// StreamPendingPage is a summary plus one page of pending entries.
type StreamPendingPage struct {
	Summary StreamPendingSummary
	Entries []StreamPendingEntry
	HasMore bool
	// Start is the cursor for the next page, empty when exhausted.
	Start string
}

// LoadStreamWindow loads up to count entries newer than nothing when
// beforeID is empty, or strictly older than beforeID, newest first.
func (s *Session) LoadStreamWindow(ctx context.Context, key, beforeID string, count int) (StreamWindow, error) {
	client := s.Client()
	if client == nil {
		return StreamWindow{}, errors.New("the connection is closed")
	}
	if count <= 0 {
		count = StreamWindowSize
	}
	end := "+"
	if beforeID != "" {
		end = "(" + beforeID
	}
	pipe := client.Pipeline()
	rangeCmd := pipe.Do(ctx, "XREVRANGE", key, end, "-", "COUNT", count+1)
	lenCmd := pipe.XLen(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return StreamWindow{}, errors.New(DescribeError(err, s.addr()))
	}
	entries, err := parseStreamEntries(rangeCmd.Val())
	if err != nil {
		return StreamWindow{}, err
	}
	w := StreamWindow{Total: lenCmd.Val()}
	if len(entries) > count {
		entries = entries[:count]
		w.HasMore = true
	}
	w.Entries = entries
	if len(entries) > 0 {
		w.Cursor = entries[len(entries)-1].ID
	}
	return w, nil
}

// parseStreamEntries converts an XRANGE/XREVRANGE reply (either decoded
// nested slices or RESP3 maps) into ordered entries.
func parseStreamEntries(reply any) ([]StreamEntry, error) {
	items, ok := asSlice(reply)
	if !ok {
		return nil, nil
	}
	out := make([]StreamEntry, 0, len(items))
	for _, raw := range items {
		entryParts, ok := asSlice(raw)
		if !ok || len(entryParts) < 2 {
			continue
		}
		entry := StreamEntry{ID: asString(entryParts[0])}
		switch fields := entryParts[1].(type) {
		case []any:
			for i := 0; i+1 < len(fields); i += 2 {
				entry.Fields = append(entry.Fields, HashEntry{
					Field: asString(fields[i]),
					Value: asString(fields[i+1]),
				})
			}
		case []string:
			for i := 0; i+1 < len(fields); i += 2 {
				entry.Fields = append(entry.Fields, HashEntry{
					Field: fields[i],
					Value: fields[i+1],
				})
			}
		case map[string]any:
			keys := make([]string, 0, len(fields))
			for k := range fields {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				entry.Fields = append(entry.Fields, HashEntry{Field: k, Value: asString(fields[k])})
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

// AddStreamEntry appends one entry. An empty id or "*" asks Redis for an
// auto ID; anything else is passed verbatim for Redis to validate. It
// returns the new entry's ID.
func (s *Session) AddStreamEntry(ctx context.Context, key, id string, fields []HashEntry) (string, error) {
	client := s.Client()
	if client == nil {
		return "", errors.New("the connection is closed")
	}
	if len(fields) == 0 {
		return "", errors.New("add at least one field and value")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		id = "*"
	}
	values := make([]any, 0, len(fields)*2)
	for i, f := range fields {
		if f.Field == "" {
			return "", fmt.Errorf("field %d has no name", i+1)
		}
		values = append(values, f.Field, f.Value)
	}
	newID, err := client.XAdd(ctx, &redis.XAddArgs{
		Stream: key,
		ID:     id,
		Values: values,
	}).Result()
	if err != nil {
		return "", errors.New(DescribeError(err, s.addr()))
	}
	return newID, nil
}

// DeleteStreamEntry deletes one entry by ID (XDEL) and reports how many
// entries were removed.
func (s *Session) DeleteStreamEntry(ctx context.Context, key, id string) (int64, error) {
	client := s.Client()
	if client == nil {
		return 0, errors.New("the connection is closed")
	}
	n, err := client.XDel(ctx, key, id).Result()
	if err != nil {
		return 0, errors.New(DescribeError(err, s.addr()))
	}
	return n, nil
}

// TrimStream runs XTRIM with MAXLEN or MINID, optionally approximate.
// Threshold is validated as a non-negative count for MAXLEN.
func (s *Session) TrimStream(ctx context.Context, key, mode, threshold string, approx bool) (int64, error) {
	client := s.Client()
	if client == nil {
		return 0, errors.New("the connection is closed")
	}
	mode = strings.ToUpper(strings.TrimSpace(mode))
	if mode != "MAXLEN" && mode != "MINID" {
		return 0, errors.New("trim by MAXLEN or MINID")
	}
	threshold = strings.TrimSpace(threshold)
	if threshold == "" {
		return 0, errors.New("enter a trim threshold")
	}
	if mode == "MAXLEN" {
		n, err := strconv.ParseInt(threshold, 10, 64)
		if err != nil || n < 0 {
			return 0, errors.New("MAXLEN takes a non-negative integer")
		}
		threshold = strconv.FormatInt(n, 10)
	}
	args := []any{"XTRIM", key, mode}
	if approx {
		args = append(args, "~")
	}
	args = append(args, threshold)
	n, err := client.Do(ctx, args...).Int64()
	if err != nil {
		return 0, errors.New(DescribeError(err, s.addr()))
	}
	return n, nil
}

// StreamGroups lists a stream's consumer groups (XINFO GROUPS), keeping
// only the fields the server reports.
func (s *Session) StreamGroups(ctx context.Context, key string) ([]StreamGroup, error) {
	client := s.Client()
	if client == nil {
		return nil, errors.New("the connection is closed")
	}
	reply, err := client.Do(ctx, "XINFO", "GROUPS", key).Result()
	if err != nil {
		return nil, errors.New(DescribeError(err, s.addr()))
	}
	items, _ := asSlice(reply)
	out := make([]StreamGroup, 0, len(items))
	for _, raw := range items {
		m := asStringMap(raw)
		g := StreamGroup{
			Name:            m["name"],
			Consumers:       parseInt(m["consumers"]),
			Pending:         parseInt(m["pending"]),
			LastDeliveredID: m["last-delivered-id"],
		}
		if v, ok := m["entries-read"]; ok && v != "" {
			g.EntriesRead = parseInt(v)
			g.HasEntriesRead = true
		}
		if v, ok := m["lag"]; ok && v != "" {
			g.Lag = parseInt(v)
			g.HasLag = true
		}
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// StreamConsumers lists a group's consumers (XINFO CONSUMERS).
func (s *Session) StreamConsumers(ctx context.Context, key, group string) ([]StreamConsumer, error) {
	client := s.Client()
	if client == nil {
		return nil, errors.New("the connection is closed")
	}
	reply, err := client.Do(ctx, "XINFO", "CONSUMERS", key, group).Result()
	if err != nil {
		return nil, errors.New(DescribeError(err, s.addr()))
	}
	items, _ := asSlice(reply)
	out := make([]StreamConsumer, 0, len(items))
	for _, raw := range items {
		m := asStringMap(raw)
		c := StreamConsumer{Name: m["name"], Pending: parseInt(m["pending"])}
		if v, ok := m["idle"]; ok && v != "" {
			c.Idle = time.Duration(parseInt(v)) * time.Millisecond
			c.HasIdle = true
		}
		if v, ok := m["inactive"]; ok && v != "" {
			c.Inactive = time.Duration(parseInt(v)) * time.Millisecond
			c.HasInactive = true
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// StreamPending loads a group's XPENDING summary and one page of up to
// count pending entries starting at start ("-" when empty). Next pages
// use the returned Start cursor.
func (s *Session) StreamPending(ctx context.Context, key, group, start string, count int) (StreamPendingPage, error) {
	client := s.Client()
	if client == nil {
		return StreamPendingPage{}, errors.New("the connection is closed")
	}
	if count <= 0 {
		count = StreamWindowSize
	}
	summaryReply, err := client.Do(ctx, "XPENDING", key, group).Result()
	if err != nil {
		return StreamPendingPage{}, errors.New(DescribeError(err, s.addr()))
	}
	page := StreamPendingPage{Summary: parsePendingSummary(summaryReply)}
	if page.Summary.Count == 0 {
		return page, nil
	}
	if strings.TrimSpace(start) == "" {
		start = "-"
	}
	reply, err := client.Do(ctx, "XPENDING", key, group, start, "+", count+1).Result()
	if err != nil {
		return StreamPendingPage{}, errors.New(DescribeError(err, s.addr()))
	}
	rows, _ := asSlice(reply)
	entries := make([]StreamPendingEntry, 0, len(rows))
	for _, raw := range rows {
		parts, ok := asSlice(raw)
		if !ok || len(parts) < 4 {
			continue
		}
		entries = append(entries, StreamPendingEntry{
			ID:            asString(parts[0]),
			Consumer:      asString(parts[1]),
			Idle:          time.Duration(parseInt(asString(parts[2]))) * time.Millisecond,
			DeliveryCount: parseInt(asString(parts[3])),
		})
	}
	if len(entries) > count {
		entries = entries[:count]
		page.HasMore = true
	}
	page.Entries = entries
	if page.HasMore && len(entries) > 0 {
		page.Start = nextStreamID(entries[len(entries)-1].ID)
	}
	return page, nil
}

// parsePendingSummary converts the XPENDING summary reply into a
// struct, tolerating nil bounds when nothing is pending.
func parsePendingSummary(reply any) StreamPendingSummary {
	parts, _ := asSlice(reply)
	var out StreamPendingSummary
	if len(parts) == 0 {
		return out
	}
	out.Count = parseInt(asString(parts[0]))
	if len(parts) > 1 {
		out.Lower = asString(parts[1])
	}
	if len(parts) > 2 {
		out.Higher = asString(parts[2])
	}
	if len(parts) > 3 {
		cons, _ := asSlice(parts[3])
		for _, raw := range cons {
			cp, ok := asSlice(raw)
			if !ok || len(cp) < 2 {
				continue
			}
			out.Consumers = append(out.Consumers, PendingConsumer{
				Name:  asString(cp[0]),
				Count: parseInt(asString(cp[1])),
			})
		}
		sort.SliceStable(out.Consumers, func(i, j int) bool {
			return out.Consumers[i].Name < out.Consumers[j].Name
		})
	}
	return out
}

// nextStreamID returns the smallest stream ID strictly greater than id.
func nextStreamID(id string) string {
	parts := strings.SplitN(strings.TrimSpace(id), "-", 2)
	ms, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil {
		return "(" + id
	}
	var seq uint64
	if len(parts) == 2 {
		seq, _ = strconv.ParseUint(parts[1], 10, 64)
	}
	if seq == math.MaxUint64 {
		return fmt.Sprintf("%d-0", ms+1)
	}
	return fmt.Sprintf("%d-%d", ms, seq+1)
}

// CreateStreamGroup creates a consumer group starting at startID ("0",
// "$" or an explicit ID; empty means "0").
func (s *Session) CreateStreamGroup(ctx context.Context, key, group, startID string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	group = strings.TrimSpace(group)
	if group == "" {
		return errors.New("enter a consumer group name")
	}
	startID = strings.TrimSpace(startID)
	if startID == "" {
		startID = "0"
	}
	if err := client.XGroupCreate(ctx, key, group, startID).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// DeleteStreamGroup destroys a consumer group (XGROUP DESTROY).
func (s *Session) DeleteStreamGroup(ctx context.Context, key, group string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	n, err := client.XGroupDestroy(ctx, key, group).Result()
	if err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	if n == 0 {
		return fmt.Errorf("no consumer group named %q", group)
	}
	return nil
}

// AckStreamPending acknowledges pending entries (XACK) and reports how
// many were acknowledged.
func (s *Session) AckStreamPending(ctx context.Context, key, group string, ids ...string) (int64, error) {
	client := s.Client()
	if client == nil {
		return 0, errors.New("the connection is closed")
	}
	if len(ids) == 0 {
		return 0, errors.New("select a pending entry to acknowledge")
	}
	n, err := client.XAck(ctx, key, group, ids...).Result()
	if err != nil {
		return 0, errors.New(DescribeError(err, s.addr()))
	}
	return n, nil
}

// SetStreamGroupID resets a group's last-delivered ID (XGROUP SETID).
func (s *Session) SetStreamGroupID(ctx context.Context, key, group, id string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("enter a stream ID, 0 or $")
	}
	if err := client.XGroupSetID(ctx, key, group, id).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// --- reply decoding helpers -----------------------------------------------

func asSlice(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out, true
	default:
		return nil, false
	}
}

func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case time.Duration:
		return strconv.FormatInt(x.Milliseconds(), 10)
	default:
		return fmt.Sprint(x)
	}
}

func parseInt(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" || s == "<nil>" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		if f, ferr := strconv.ParseFloat(s, 64); ferr == nil {
			return int64(f)
		}
	}
	return n
}

// asStringMap converts a reply map — RESP3 map, flat key/value array, or
// nested pairs — into a string map. Nil values are omitted so callers
// can treat them as absent.
func asStringMap(v any) map[string]string {
	out := map[string]string{}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if val != nil {
				out[k] = asString(val)
			}
		}
	case map[any]any:
		for k, val := range x {
			if val != nil {
				out[asString(k)] = asString(val)
			}
		}
	case []any:
		for i := 0; i+1 < len(x); i += 2 {
			if x[i+1] == nil {
				continue
			}
			out[asString(x[i])] = asString(x[i+1])
		}
	}
	return out
}
