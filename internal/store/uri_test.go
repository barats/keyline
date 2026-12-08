package store

import (
	"testing"
)

func TestParseRedisURI(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want URI
	}{
		{
			name: "plain localhost",
			raw:  "redis://127.0.0.1:6379",
			want: URI{Addr: "127.0.0.1:6379"},
		},
		{
			name: "default port",
			raw:  "redis://redis.internal",
			want: URI{Addr: "redis.internal:6379"},
		},
		{
			name: "tls scheme",
			raw:  "rediss://redis.internal:6380",
			want: URI{TLS: true, Addr: "redis.internal:6380"},
		},
		{
			name: "password only",
			raw:  "redis://:s3cret@10.0.0.1:6379",
			want: URI{Addr: "10.0.0.1:6379", Password: "s3cret"},
		},
		{
			name: "user and password",
			raw:  "redis://default:s3cret@10.0.0.1",
			want: URI{Addr: "10.0.0.1:6379", Username: "default", Password: "s3cret"},
		},
		{
			name: "db in path",
			raw:  "redis://127.0.0.1:6379/3",
			want: URI{Addr: "127.0.0.1:6379", DB: 3, HasDB: true},
		},
		{
			name: "everything",
			raw:  "rediss://alice:pw@redis.internal:7000/5",
			want: URI{TLS: true, Addr: "redis.internal:7000", Username: "alice", Password: "pw", DB: 5, HasDB: true},
		},
		{
			name: "query params ignored",
			raw:  "rediss://redis.internal:6379/0?ssl_cert_reqs=required",
			want: URI{TLS: true, Addr: "redis.internal:6379", DB: 0, HasDB: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRedisURI(tc.raw)
			if err != nil {
				t.Fatalf("parse %q: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseRedisURIErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"bad scheme", "http://redis.internal:6379"},
		{"no scheme", "redis.internal:6379"},
		{"no host", "redis://"},
		{"bad db", "redis://127.0.0.1:6379/two"},
		{"negative db", "redis://127.0.0.1:6379/-1"},
		{"garbage", "redis://%zz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseRedisURI(tc.raw); err == nil {
				t.Fatalf("parse %q: expected an error", tc.raw)
			}
		})
	}
}

func TestParseRedisURITrimsSpace(t *testing.T) {
	got, err := ParseRedisURI("  redis://127.0.0.1:6379 \n")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.Addr != "127.0.0.1:6379" {
		t.Fatalf("addr = %q", got.Addr)
	}
}
