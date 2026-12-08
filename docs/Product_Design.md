# Redis client — product design

A lightweight, native desktop Redis client written in Go with [MyGo](https://mygo.run). The app is a single small binary (about 7–10 MB) that draws its own UI on the GPU. No Electron, no bundled browser, no webview on the main path.

Working name: **Keyline**.

## Why this app

Free Redis GUIs that people actually use (RedisInsight, Another Redis Desktop Manager) are capable and free, but they are Electron-class apps. They start slower and sit heavier in memory than a tool you open ten times a day. Lighter options exist (Tiny RDM, Medis, multi-database clients), yet a dedicated, pure-native, Redis-only client with a tiny footprint is still rare.

Keyline is aimed at that gap: a Redis-only tool that feels like a system utility.

## Positioning

- **Who it is for.** Developers and operators who open Redis often: local instances, staging, production over SSH or TLS, Sentinel, and Cluster.
- **What it is not.** Not a multi-database IDE. Not an official Redis diagnostic suite that tries to replace RedisInsight’s profiler and module workbench on day one.
- **Promise.** Instant start, low idle memory, keyboard-first browsing of large keyspaces, every common Redis type editable without leaving the window.

## Platform and stack

| Layer | Choice | Notes |
| --- | --- | --- |
| UI | MyGo native UI (`ui` package) | GPU-drawn, no webview for the main window |
| Language | Go 1.27+ | Pure Go desktop build, no cgo |
| Redis | `github.com/redis/go-redis/v9` | Standalone, Sentinel, Cluster, TLS, RESP |
| Targets | macOS, Linux, Windows | Cross-compile from any machine |
| License intent | MIT (or similarly permissive) | Open source |

A webview may be embedded later inside a native window for one hard visualization (for example an interactive memory chart). The chrome, key browser, and editors stay native.

## Design principles

1. **Scan, don’t dump.** Large keyspaces are loaded with `SCAN` and a cursor. The list is virtualized. The app never tries to materialize every key before painting.
2. **Heavy work stays off the frame.** Parsing large hashes, JSON, and streams runs in goroutines. The view only reads signals for what is on screen.
3. **Keyboard first.** Arrow keys move the selection, Enter opens a key, type-to-filter is always available, common actions have accelerators.
4. **Honest about production.** Destructive actions (delete key, flush DB, overwrite a large value) confirm. Connection secrets are stored with the OS secret store when one exists.
5. **Small by default.** Idle target is roughly 45–60 MB and a cold window under a few hundred milliseconds. Features that pull in a webview are opt-in.

## Information architecture

One main window, three regions:

```text
┌ Connections ────────┬ Key browser ──────────────┬ Value inspector ─┐
│ + New connection    │ filter…          db 0 ▾   │ key name   TTL   │
│ ▸ local             │ user:42                   │ type badge       │
│ ▸ staging (ssh)     │ user:43                   │                  │
│ ▸ prod-cluster      │ session:…                 │ editor by type   │
│                     │                           │                  │
├─────────────────────┴───────────────────────────┴──────────────────┤
│ Console   redis> GET user:42                                      │
└────────────────────────────────────────────────────────────────────┘
```

- **Connections** — saved profiles, grouped if the user wants folders. Status (connected, auth failed, reconnecting).
- **Key browser** — current logical database, filter, virtualized keys with type icons and TTL.
- **Inspector** — the selected key. Editors change with the type.
- **Console** — optional bottom panel. Command input, history, and a scrollback of replies. Not a full terminal emulator in v1.

Secondary windows (later): slow log, memory sampler, pub/sub listener, bulk TTL tools.

## Designed features

### v1 — usable daily client

**Connections**

- Profiles: name, host, port, username, password, logical DB, TLS (on/off, skip-verify only as an explicit advanced toggle).
- Modes: direct, Redis Sentinel, Redis Cluster.
- SSH tunnel: jump host, user, key or agent.
- Test connection before save.
- Reconnect with backoff. Show the last error in the sidebar, not only in a modal.
- Persist profiles locally. Passwords go to the OS secret store (Keychain / libsecret / Windows Credential Manager) rather than a plain JSON file when the platform allows it.

**Key browser**

- `SCAN` with match pattern and a reasonable count. Infinite scroll / “load more” as the user nears the end of the loaded window.
- Filter box that restarts the scan (debounced).
- Type glyph and TTL on each row when cheap to show (TTL can be lazy: only for visible rows).
- Select a key to inspect. Multi-select later, not required for v1.
- Database selector (0–15) for standalone and Sentinel. Hidden or disabled where Cluster has a single keyspace.
- Create key (choose type, then a minimal editor).
- Delete selected key with confirmation. Optional “unlink” vs `DEL`.
- Rename.
- Set or clear TTL (`EXPIRE` / `PERSIST`).
- Refresh the current scan window without resetting the filter.

**Value inspector**

| Type | v1 editor |
| --- | --- |
| String | Text view with modes: raw, pretty JSON if it parses, hex. Save writes `SET` and preserves TTL unless the user changes it. |
| Hash | Sortable field/value table. Add, edit, delete field (`HSET` / `HDEL`). Paginate large hashes with `HSCAN`. |
| List | Index + value. Push/pop and edit by index for modest lists. `LRANGE` windows for large lists. |
| Set | Members via `SSCAN`. Add and remove. |
| Sorted set | Member + score via `ZSCAN` or score-range pages. Add, update score, remove. |
| Stream | Recent entries (`XREVRANGE` window), entry id, field map. Read-only in v1 is acceptable; append (`XADD`) is a stretch goal for v1. |

Common inspector chrome:

- Key name (copy), type, encoding if `OBJECT ENCODING` is available, memory usage via `MEMORY USAGE` when the server supports it, TTL countdown.
- Size warning before loading a value over a threshold (configurable, default something like 1 MB or N elements).
- Copy value / copy key.

**Console**

- Single-line (and shift-enter multiline) command box.
- History (up/down), persisted per profile.
- Replies rendered as text. Errors shown inline, not as a crash.
- Commands run on the active connection and current DB.
- Dangerous commands (`FLUSHDB`, `FLUSHALL`, `DEBUG`, `SHUTDOWN`, `CONFIG SET`) require an extra confirm. A setting can block them entirely.

**App shell**

- System menu: connections, view (toggle console), theme.
- Theme follows the OS, with an override (light / dark / system).
- Single-instance: opening a second launch focuses the existing window.
- About, and a plain-text log the user can open when a connection fails.

### v1.1 — the features that make it stick

- SSH tunnels that survive reconnect.
- ACL usernames everywhere, not only `requirepass`.
- Pub/sub panel: subscribe to patterns, live message list, publish.
- Slow log viewer (`SLOWLOG GET`).
- Bulk actions on the current filter: delete matching (with a typed confirmation of the pattern), set TTL on loaded selection.
- JSON module awareness: if the value is a RedisJSON document, offer a tree in addition to raw text. Fail soft when the module is absent.
- Import / export of selected keys as JSON (not a full RDB replacement).
- Connection folders and duplicate-profile.
- Command favorites.

### Later — only if the core stays fast

- Memory analysis that does not pretend to be RedisInsight (sample big keys with `MEMORY USAGE` + `SCAN`, show a bar list).
- Stream consumer groups: list groups, pending, claim is explicit and confirmed.
- Read replicas vs primary indicator.
- Keyspace notifications (`NOTIFY-KEYSPACE-EVENTS`) as an opt-in live tail.
- Embedded webview chart for one visualization if native drawing is the wrong tool.
- Auto-update via MyGo’s signed updater.

### Explicitly out of scope for a long time

- SQL and other databases.
- Acting as a Redis proxy or shared team server.
- Cloud-account billing, Redis Cloud org management.
- A full redis-cli compatibility promise (every obscure command, every redis-cli flag).
- Bundling Redis itself.

## Connection model

```text
Profile
  id, name, mode (direct | sentinel | cluster)
  addrs[]
  username, secret-ref
  db            # standalone / sentinel only
  tls { enabled, server-name, insecure-skip-verify }
  ssh { host, user, key-ref } | none
  last-error, last-connected-at
```

Runtime:

- One `go-redis` client per open profile.
- UI never calls Redis on the frame path. Each action is a command with context cancellation when the user switches keys or closes the profile.
- Scan state (cursor, match, loaded keys, selection) lives in signals next to the connection.
- Switching profiles cancels in-flight scans.

## Key browser data flow

1. User changes filter or database.
2. Cancel the previous scan context.
3. `SCAN` / `HSCAN`-style iteration in a goroutine, appending batches to a signal.
4. The list virtualizes over that slice. Type and TTL are filled for the visible range with a small pipeline, not one round trip per row if it can be pipelined.
5. Selecting a key starts a typed load (`GET`, `HSCAN`, `LRANGE` window, …) with the size guard.

This is the feature that has to feel better than Electron clients. If the list stutters on a few hundred thousand keys, the product fails its own pitch.

## Safety

- No command from the key browser is unconfirmed when it destroys data.
- Console blocklist for flush/shutdown/config, overridable in settings with a warning.
- TLS skip-verify is off by default and labeled.
- Secrets are not written into the support log.
- The app does not phone home.

## Settings

- Theme.
- Scan count (default 200–500).
- Large-value threshold.
- Block dangerous console commands (default on).
- Console history length.
- Confirm on delete (default on; cannot disable flush confirms).

## Packaging

MyGo’s normal outputs:

- macOS: `.app` and disk image, signed when the maintainer has a certificate.
- Linux: binary plus desktop entry, `.deb` / `.rpm`.
- Windows: `.exe` and installer.

Idle and startup numbers should be listed in the README from a real measurement (Apple Silicon and one Linux box), not from marketing copy.

## Open-source stance

Ship it. The market already has good free tools, so the README should lead with the differentiator (native UI, small binary, Redis-only, keyboard-first large keyspaces) and a short honest comparison, not a claim of being “the best Redis GUI.”

MVP bar before a public 0.1:

1. Direct + TLS connection, saved profiles.
2. SCAN browser that stays responsive.
3. Editors for string, hash, list, set, and zset.
4. Delete, TTL, rename.
5. Console with history and a dangerous-command gate.
6. Dark/light theme.

Sentinel, Cluster, and SSH can follow in 0.2 if 0.1 is already pleasant. A half-finished cluster mode is worse than a label that says “standalone only.”

## Success criteria

- Cold start feels immediate next to RedisInsight / ARDM on the same machine.
- Idle memory stays in the tens of megabytes with one connection open and no scan running.
- Browsing a keyspace of 100k+ keys does not freeze the window.
- A developer can do the daily loop — connect, find a key, read it, edit a field, run one command — without reading docs.

## Non-goals for the design doc itself

This document does not pin MyGo widget names or file layout. Those follow the native template (`main.go` view, signals, `go-redis` behind a small client wrapper) once implementation starts.
