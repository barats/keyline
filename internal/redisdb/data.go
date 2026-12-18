package redisdb

// Data workflows (v0.3, Tech_Design §16): RedisJSON capability probe,
// JSON root load/save, key duplication via COPY, and the versioned
// keyline-export v1 encode/validate/import contract.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Export format constants.
const (
	ExportFormat   = "keyline-export"
	ExportVersion  = 1
	MaxExportBytes = 64 << 20
)

// --- RedisJSON capability --------------------------------------------------

// HasJSON probes once per connection for RedisJSON: COMMAND INFO
// JSON.GET, falling back to MODULE LIST module names. The result is
// cached until the connection is re-established.
func (s *Session) HasJSON(ctx context.Context) bool {
	s.mu.Lock()
	if s.jsonProbe != 0 {
		v := s.jsonProbe == 1
		s.mu.Unlock()
		return v
	}
	s.mu.Unlock()

	found := false
	client := s.Client()
	if client != nil {
		if reply, err := client.Do(ctx, "COMMAND", "INFO", "JSON.GET").Result(); err == nil {
			// Redis returns one entry per requested command name; check the
			// name inside the entry so a server (or proxy) that returns the
			// whole command table does not read as support.
			if items, ok := asSlice(reply); ok {
				for _, raw := range items {
					parts, ok := asSlice(raw)
					if !ok || len(parts) == 0 {
						continue
					}
					name := strings.ToLower(asString(parts[0]))
					if name == "json" || name == "json.get" || strings.HasPrefix(name, "json.") {
						found = true
						break
					}
				}
			}
		}
		if !found {
			if reply, err := client.Do(ctx, "MODULE", "LIST").Result(); err == nil {
				items, _ := asSlice(reply)
				for _, raw := range items {
					name := strings.ToLower(asStringMap(raw)["name"])
					if strings.Contains(name, "rejson") || name == "json" {
						found = true
						break
					}
				}
			}
		}
	}
	s.mu.Lock()
	if found {
		s.jsonProbe = 1
	} else {
		s.jsonProbe = 2
	}
	s.mu.Unlock()
	return found
}

// JSONAvailable reports the cached capability without probing.
func (s *Session) JSONAvailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jsonProbe == 1
}

// DisplayType maps ReJSON-RL/json to "json" only when the probe found
// the module; everything else passes through.
func (s *Session) DisplayType(typ string) string {
	if typ == "ReJSON-RL" || typ == "json" {
		if s.JSONAvailable() {
			return "json"
		}
		return typ
	}
	return typ
}

// LoadJSON reads a JSON key's root value via JSON.GET.
func (s *Session) LoadJSON(ctx context.Context, key string) (string, error) {
	client := s.Client()
	if client == nil {
		return "", errors.New("the connection is closed")
	}
	reply, err := client.Do(ctx, "JSON.GET", key).Result()
	if err != nil {
		return "", errors.New(DescribeError(err, s.addr()))
	}
	if s, ok := reply.(string); ok {
		return s, nil
	}
	return asString(reply), nil
}

// SaveJSON validates the text with encoding/json, then writes the root
// with JSON.SET key $ value. TTL is untouched.
func (s *Session) SaveJSON(ctx context.Context, key, value string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	if !json.Valid([]byte(value)) {
		return errors.New("the value is not valid JSON")
	}
	if err := client.Do(ctx, "JSON.SET", key, "$", value).Err(); err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	return nil
}

// --- duplicate -------------------------------------------------------------

// DuplicateKey copies a key to a free target name with COPY, preserving
// type, encoding, value and TTL. Missing COPY support (pre-6.2) gets a
// clear error.
func (s *Session) DuplicateKey(ctx context.Context, from, to string) error {
	client := s.Client()
	if client == nil {
		return errors.New("the connection is closed")
	}
	to = strings.TrimSpace(to)
	if to == "" {
		return errors.New("enter a target key name")
	}
	if to == from {
		return errors.New("the target name must differ from the source key")
	}
	exists, err := client.Exists(ctx, to).Result()
	if err != nil {
		return errors.New(DescribeError(err, s.addr()))
	}
	if exists > 0 {
		return fmt.Errorf("a key named %q already exists", to)
	}
	n, err := client.Do(ctx, "COPY", from, to).Int64()
	if err != nil {
		if isUnsupportedErr(err) || strings.Contains(strings.ToLower(err.Error()), "wrong number of arguments") {
			return errors.New("this Redis server does not support COPY — duplicating keys needs Redis 6.2 or later")
		}
		return errors.New(DescribeError(err, s.addr()))
	}
	if n == 0 {
		return fmt.Errorf("key %q no longer exists", from)
	}
	return nil
}

// --- export document -------------------------------------------------------

type exportField struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

type exportZSet struct {
	Member string  `json:"member"`
	Score  float64 `json:"score"`
}

type exportStreamEntry struct {
	ID     string        `json:"id"`
	Fields []exportField `json:"fields"`
}

// ExportKey is one key in the export document. Value's shape depends on
// Type (Tech_Design §16).
type ExportKey struct {
	Key   string          `json:"key"`
	Type  string          `json:"type"`
	TTLMS *int64          `json:"ttl_ms,omitempty"`
	Value json.RawMessage `json:"value"`
}

// ExportDocument is the keyline-export v1 file.
type ExportDocument struct {
	Format  string      `json:"format"`
	Version int         `json:"version"`
	Keys    []ExportKey `json:"keys"`
}

// ExportReport names keys that were skipped while reading.
type ExportReport struct {
	Skipped []SkippedKey
}

// SkippedKey is one key not exported, with the reason.
type SkippedKey struct {
	Key    string
	Reason string
}

// ReadExportKeys reads full values for keys off the caller's thread,
// returning a deterministic v1 document (keys sorted by name, hash fields
// by field, set members sorted, zset by score/member, list and stream
// order preserved). Unsupported types and missing keys are skipped and
// named in the report; payloads over 64 MiB are refused.
func (s *Session) ReadExportKeys(ctx context.Context, keys []string) (ExportDocument, ExportReport, error) {
	client := s.Client()
	if client == nil {
		return ExportDocument{}, ExportReport{}, errors.New("the connection is closed")
	}
	doc := ExportDocument{Format: ExportFormat, Version: ExportVersion, Keys: []ExportKey{}}
	var report ExportReport
	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)
	seen := map[string]bool{}
	for _, key := range sorted {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if ctx.Err() != nil {
			return ExportDocument{}, report, ctx.Err()
		}
		ek, reason, err := s.exportOne(ctx, client, key)
		if err != nil {
			return ExportDocument{}, report, err
		}
		if reason != "" {
			report.Skipped = append(report.Skipped, SkippedKey{Key: key, Reason: reason})
			continue
		}
		doc.Keys = append(doc.Keys, ek)
	}
	if _, err := EncodeExport(doc); err != nil {
		return ExportDocument{}, report, err
	}
	return doc, report, nil
}

func (s *Session) exportOne(ctx context.Context, client *redis.Client, key string) (ExportKey, string, error) {
	meta, err := s.LoadMeta(ctx, key)
	if err != nil {
		return ExportKey{}, "", err
	}
	if meta.Missing {
		return ExportKey{}, "key no longer exists", nil
	}
	typ := s.DisplayType(meta.Type)
	ttlMS := int64(-1)
	if meta.TTLKnown && !meta.NoExpiry && meta.TTL > 0 {
		ttlMS = meta.TTL.Milliseconds()
	}
	ek := ExportKey{Key: key, Type: typ}
	if ttlMS >= 0 {
		v := ttlMS
		ek.TTLMS = &v
	}
	raw, reason, err := s.readExportValue(ctx, client, key, typ)
	if err != nil {
		return ExportKey{}, "", err
	}
	if reason != "" {
		return ExportKey{}, reason, nil
	}
	ek.Value = raw
	return ek, "", nil
}

func (s *Session) readExportValue(ctx context.Context, client *redis.Client, key, typ string) (json.RawMessage, string, error) {
	switch typ {
	case "string":
		v, err := client.Get(ctx, key).Result()
		if errors.Is(err, redis.Nil) {
			return nil, "key no longer exists", nil
		}
		if err != nil {
			return nil, "", errors.New(DescribeError(err, s.addr()))
		}
		b, err := json.Marshal(v)
		return b, "", err
	case "hash":
		var fields []exportField
		var cursor uint64
		for {
			flat, next, err := client.HScan(ctx, key, cursor, "", 1000).Result()
			if err != nil {
				return nil, "", errors.New(DescribeError(err, s.addr()))
			}
			for _, p := range pairs(flat) {
				fields = append(fields, exportField{Field: p[0], Value: p[1]})
			}
			cursor = next
			if cursor == 0 {
				break
			}
		}
		sort.SliceStable(fields, func(i, j int) bool { return fields[i].Field < fields[j].Field })
		if fields == nil {
			fields = []exportField{}
		}
		b, err := json.Marshal(fields)
		return b, "", err
	case "list":
		items := []string{}
		for offset := int64(0); ; offset += 500 {
			page, err := client.LRange(ctx, key, offset, offset+499).Result()
			if err != nil {
				return nil, "", errors.New(DescribeError(err, s.addr()))
			}
			items = append(items, page...)
			if len(page) < 500 {
				break
			}
		}
		b, err := json.Marshal(items)
		return b, "", err
	case "set":
		members := []string{}
		var cursor uint64
		for {
			page, next, err := client.SScan(ctx, key, cursor, "", 1000).Result()
			if err != nil {
				return nil, "", errors.New(DescribeError(err, s.addr()))
			}
			members = append(members, page...)
			cursor = next
			if cursor == 0 {
				break
			}
		}
		sort.Strings(members)
		b, err := json.Marshal(members)
		return b, "", err
	case "zset":
		var entries []exportZSet
		var cursor uint64
		for {
			flat, next, err := client.ZScan(ctx, key, cursor, "", 1000).Result()
			if err != nil {
				return nil, "", errors.New(DescribeError(err, s.addr()))
			}
			for i := 0; i+1 < len(flat); i += 2 {
				score, err := strconv.ParseFloat(flat[i+1], 64)
				if err != nil {
					return nil, "", fmt.Errorf("member %q has unreadable score", flat[i])
				}
				entries = append(entries, exportZSet{Member: flat[i], Score: score})
			}
			cursor = next
			if cursor == 0 {
				break
			}
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].Score != entries[j].Score {
				return entries[i].Score < entries[j].Score
			}
			return entries[i].Member < entries[j].Member
		})
		if entries == nil {
			entries = []exportZSet{}
		}
		b, err := json.Marshal(entries)
		return b, "", err
	case "stream":
		entries := []exportStreamEntry{}
		start := "-"
		for {
			reply, err := client.Do(ctx, "XRANGE", key, start, "+", "COUNT", 500).Result()
			if err != nil {
				return nil, "", errors.New(DescribeError(err, s.addr()))
			}
			page, _ := parseStreamEntries(reply)
			if len(page) == 0 {
				break
			}
			for _, e := range page {
				ef := exportStreamEntry{ID: e.ID, Fields: make([]exportField, 0, len(e.Fields))}
				for _, f := range e.Fields {
					ef.Fields = append(ef.Fields, exportField(f))
				}
				entries = append(entries, ef)
			}
			if len(page) < 500 {
				break
			}
			last := page[len(page)-1].ID
			start = "(" + last
		}
		b, err := json.Marshal(entries)
		return b, "", err
	case "json":
		text, err := s.LoadJSON(ctx, key)
		if err != nil {
			return nil, "", err
		}
		if !json.Valid([]byte(text)) {
			return nil, "", fmt.Errorf("key %q holds invalid JSON", key)
		}
		return json.RawMessage(text), "", nil
	default:
		return nil, "type " + typ + " is not supported for export", nil
	}
}

// EncodeExport marshals a document and enforces the 64 MiB cap.
func EncodeExport(doc ExportDocument) ([]byte, error) {
	if doc.Format == "" {
		doc.Format = ExportFormat
	}
	if doc.Format != ExportFormat {
		return nil, fmt.Errorf("unsupported export format %q", doc.Format)
	}
	if doc.Version == 0 {
		doc.Version = ExportVersion
	}
	if doc.Version != ExportVersion {
		return nil, fmt.Errorf("unsupported export version %d", doc.Version)
	}
	if doc.Keys == nil {
		doc.Keys = []ExportKey{}
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	if len(b) > MaxExportBytes {
		return nil, fmt.Errorf("the export is %d MiB, over the 64 MiB cap — select fewer keys or narrow the selection", len(b)>>20)
	}
	return b, nil
}

// ParseExportDocument validates and decodes a keyline-export v1 file.
// Any format, version, duplicate-name, TTL or value-shape error rejects
// the whole file before any write.
func ParseExportDocument(data []byte) (ExportDocument, error) {
	var doc ExportDocument
	if len(data) > MaxExportBytes {
		return doc, errors.New("the file is over the 64 MiB import cap")
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, fmt.Errorf("not a valid keyline export file: %v", err)
	}
	if doc.Format != ExportFormat {
		return doc, fmt.Errorf("unsupported file format %q — expected %q", doc.Format, ExportFormat)
	}
	if doc.Version != ExportVersion {
		return doc, fmt.Errorf("unsupported export version %d — this app reads version %d", doc.Version, ExportVersion)
	}
	seen := map[string]bool{}
	for i := range doc.Keys {
		k := &doc.Keys[i]
		if strings.TrimSpace(k.Key) == "" {
			return doc, fmt.Errorf("key %d has an empty name", i+1)
		}
		if seen[k.Key] {
			return doc, fmt.Errorf("duplicate key name %q in file", k.Key)
		}
		seen[k.Key] = true
		if k.TTLMS != nil && *k.TTLMS < -1 {
			return doc, fmt.Errorf("key %q has an invalid ttl_ms %d", k.Key, *k.TTLMS)
		}
		if len(k.Value) == 0 || string(k.Value) == "null" {
			return doc, fmt.Errorf("key %q has no value", k.Key)
		}
		if err := validateExportValue(k.Type, k.Value); err != nil {
			return doc, fmt.Errorf("key %q: %v", k.Key, err)
		}
	}
	return doc, nil
}

func validateExportValue(typ string, raw json.RawMessage) error {
	switch typ {
	case "string":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return errors.New("string value must be a JSON string")
		}
	case "hash":
		var fields []exportField
		if err := json.Unmarshal(raw, &fields); err != nil {
			return errors.New("hash value must be a list of {field, value} pairs")
		}
		for _, f := range fields {
			if f.Field == "" {
				return errors.New("hash field names must not be empty")
			}
		}
	case "list", "set":
		var items []string
		if err := json.Unmarshal(raw, &items); err != nil {
			return fmt.Errorf("%s value must be a list of strings", typ)
		}
	case "zset":
		var entries []exportZSet
		if err := json.Unmarshal(raw, &entries); err != nil {
			return errors.New("zset value must be a list of {member, score} pairs")
		}
		for _, e := range entries {
			if e.Member == "" {
				return errors.New("zset member names must not be empty")
			}
		}
	case "stream":
		var entries []exportStreamEntry
		if err := json.Unmarshal(raw, &entries); err != nil {
			return errors.New("stream value must be a list of {id, fields} entries")
		}
		for _, e := range entries {
			if e.ID == "" {
				return errors.New("stream entries need an id")
			}
			if len(e.Fields) == 0 {
				return errors.New("stream entries need at least one field")
			}
			for _, f := range e.Fields {
				if f.Field == "" {
					return errors.New("stream field names must not be empty")
				}
			}
		}
	case "json":
		if !json.Valid(raw) {
			return errors.New("json value is not valid JSON")
		}
	case "":
		return errors.New("type is missing")
	default:
		// Unknown/unsupported types are reported per key at import time;
		// their shapes are not interpreted here.
	}
	return nil
}

// --- import ----------------------------------------------------------------

// ImportPlanItem is one preview row.
type ImportPlanItem struct {
	Key    string
	Type   string
	TTLMS  *int64
	Exists bool
}

// ImportOptions control apply.
type ImportOptions struct {
	Overwrite bool
}

// ImportItemResult is one per-key outcome.
type ImportItemResult struct {
	Key    string
	Type   string
	Status string // "imported", "skipped", "failed"
	Reason string
}

// ImportResult is the final summary.
type ImportResult struct {
	Imported int
	Skipped  int
	Failed   int
	Items    []ImportItemResult
}

// PlanImport checks existence for every key in the document.
func (s *Session) PlanImport(ctx context.Context, doc ExportDocument) ([]ImportPlanItem, error) {
	client := s.Client()
	if client == nil {
		return nil, errors.New("the connection is closed")
	}
	out := make([]ImportPlanItem, 0, len(doc.Keys))
	for start := 0; start < len(doc.Keys); start += bulkChunk {
		end := min(start+bulkChunk, len(doc.Keys))
		chunk := doc.Keys[start:end]
		pipe := client.Pipeline()
		cmds := make([]*redis.IntCmd, len(chunk))
		for i, k := range chunk {
			cmds[i] = pipe.Exists(ctx, k.Key)
		}
		_, _ = pipe.Exec(ctx)
		for i, k := range chunk {
			n, err := cmds[i].Result()
			if err != nil {
				return nil, errors.New(DescribeError(err, s.addr()))
			}
			out = append(out, ImportPlanItem{Key: k.Key, Type: k.Type, TTLMS: k.TTLMS, Exists: n > 0})
		}
	}
	return out, nil
}

// ApplyImport writes the document's supported keys. Existing keys are
// skipped unless opts.Overwrite is set; unsupported types and per-key
// failures are reported with reasons.
func (s *Session) ApplyImport(ctx context.Context, doc ExportDocument, opts ImportOptions) (ImportResult, error) {
	client := s.Client()
	if client == nil {
		return ImportResult{}, errors.New("the connection is closed")
	}
	var res ImportResult
	hasJSON := s.HasJSON(ctx)
	for _, k := range doc.Keys {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		item := s.importOne(ctx, client, k, opts, hasJSON)
		switch item.Status {
		case "imported":
			res.Imported++
		case "skipped":
			res.Skipped++
		default:
			res.Failed++
		}
		res.Items = append(res.Items, item)
	}
	return res, nil
}

func (s *Session) importOne(ctx context.Context, client *redis.Client, k ExportKey, opts ImportOptions, hasJSON bool) ImportItemResult {
	item := ImportItemResult{Key: k.Key, Type: k.Type}
	exists, err := client.Exists(ctx, k.Key).Result()
	if err != nil {
		item.Status, item.Reason = "failed", DescribeError(err, s.addr())
		return item
	}
	if exists > 0 && !opts.Overwrite {
		item.Status, item.Reason = "skipped", "key already exists"
		return item
	}
	typ := k.Type
	if typ == "json" && !hasJSON {
		item.Status, item.Reason = "failed", "RedisJSON is not available on this server"
		return item
	}
	// Validate shape now for supported types so a malformed key does not
	// destroy an existing value on overwrite.
	switch typ {
	case "string", "hash", "list", "set", "zset", "stream", "json":
		if err := validateExportValue(typ, k.Value); err != nil {
			item.Status, item.Reason = "failed", err.Error()
			return item
		}
	default:
		item.Status, item.Reason = "failed", "type "+typ+" is not supported for import"
		return item
	}
	if exists > 0 {
		if err := client.Del(ctx, k.Key).Err(); err != nil {
			item.Status, item.Reason = "failed", DescribeError(err, s.addr())
			return item
		}
	}
	if err := writeImportValue(ctx, client, k, typ); err != nil {
		item.Status, item.Reason = "failed", DescribeError(err, s.addr())
		return item
	}
	if k.TTLMS != nil && *k.TTLMS >= 0 {
		if err := client.PExpire(ctx, k.Key, time.Duration(*k.TTLMS)*time.Millisecond).Err(); err != nil {
			item.Status, item.Reason = "failed", DescribeError(err, s.addr())
			return item
		}
	}
	item.Status = "imported"
	return item
}

func writeImportValue(ctx context.Context, client *redis.Client, k ExportKey, typ string) error {
	switch typ {
	case "string":
		var v string
		if err := json.Unmarshal(k.Value, &v); err != nil {
			return err
		}
		return client.Set(ctx, k.Key, v, 0).Err()
	case "hash":
		var fields []exportField
		if err := json.Unmarshal(k.Value, &fields); err != nil {
			return err
		}
		if len(fields) == 0 {
			return errors.New("hash value has no fields")
		}
		args := make([]any, 0, len(fields)*2)
		for _, f := range fields {
			args = append(args, f.Field, f.Value)
		}
		return client.HSet(ctx, k.Key, args...).Err()
	case "list":
		var items []string
		if err := json.Unmarshal(k.Value, &items); err != nil {
			return err
		}
		if len(items) == 0 {
			return errors.New("list value has no items")
		}
		args := make([]any, len(items))
		for i, v := range items {
			args[i] = v
		}
		return client.RPush(ctx, k.Key, args...).Err()
	case "set":
		var members []string
		if err := json.Unmarshal(k.Value, &members); err != nil {
			return err
		}
		if len(members) == 0 {
			return errors.New("set value has no members")
		}
		args := make([]any, len(members))
		for i, v := range members {
			args[i] = v
		}
		return client.SAdd(ctx, k.Key, args...).Err()
	case "zset":
		var entries []exportZSet
		if err := json.Unmarshal(k.Value, &entries); err != nil {
			return err
		}
		if len(entries) == 0 {
			return errors.New("zset value has no members")
		}
		zs := make([]redis.Z, len(entries))
		for i, e := range entries {
			zs[i] = redis.Z{Score: e.Score, Member: e.Member}
		}
		return client.ZAdd(ctx, k.Key, zs...).Err()
	case "stream":
		var entries []exportStreamEntry
		if err := json.Unmarshal(k.Value, &entries); err != nil {
			return err
		}
		if len(entries) == 0 {
			return errors.New("stream value has no entries")
		}
		for _, e := range entries {
			args := make([]any, 0, len(e.Fields)*2)
			for _, f := range e.Fields {
				args = append(args, f.Field, f.Value)
			}
			if err := client.XAdd(ctx, &redis.XAddArgs{Stream: k.Key, ID: e.ID, Values: args}).Err(); err != nil {
				return err
			}
		}
		return nil
	case "json":
		return client.Do(ctx, "JSON.SET", k.Key, "$", string(k.Value)).Err()
	default:
		return fmt.Errorf("cannot import type %s", typ)
	}
}
