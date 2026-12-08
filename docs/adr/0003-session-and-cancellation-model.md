# Session and cancellation model

All Redis access funnels through one `redisdb.Session` per open profile; every UI action runs
as a goroutine with a context derived from the session's, and views never import go-redis.
This puts cancellation (profile switch, key switch, window close), the large-value guard, the
scan pipeline, and visible-range prefetch in one testable seam instead of scattering
round-trips across view code.

**Considered Options**

- Calling go-redis directly from view code — rejected: blocks the frame path, duplicates
  cancellation logic per feature, and makes the "scan, don't dump" principle unenforceable.
- A global connection pool shared across profiles — rejected: profile-scoped lifetime and
  error surfacing ("last error" in the sidebar) need a per-profile owner.

**Consequences**

- `internal/redisdb` is the only package that imports `go-redis`; it is unit-tested against
  miniredis without any UI.
- Switching profiles cancels the session context, which cancels every in-flight scan, load,
  and console command under it.
