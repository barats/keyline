# Keyline — Technical Design (0.1)

Status: accepted 2026-12-08, from the design interview recorded in Appendix A.

Companion documents:

- [Product_Design.md](./Product_Design.md) — product vision, scope, and feature list. It owns
  *what* Keyline is; this document owns *how*.
- [adr/0001](./adr/0001-native-ui-with-mygo.md) … [adr/0006](./adr/0006-testing-strategy.md) —
  the architecture decisions and their trade-offs.
- [MyGo_Research.md](./MyGo_Research.md) — verified facts about the UI framework (fetched
  2026-12-08).

## 1. Stack and toolchain

| Layer | Choice | Notes |
| --- | --- | --- |
| UI | MyGo `ui` package (native, GPU-drawn) | Pinned `v1.0.0-beta.6`; upgrades only at milestone boundaries (ADR 0001) |
| Language | Go 1.27.3+ | MyGo's `go.mod` floor; the local default is 1.27.4 |
| Redis | `github.com/redis/go-redis/v9` | Direct + TLS in 0.1; Sentinel/Cluster/SSH stored in the schema, gated to 0.2 |
| Secrets | OS secret store via pure-Go routes | Keychain CLI / libsecret D-Bus / Windows Credential Manager (ADR 0002) |
| Tests | miniredis (unit); Redis 8 + Valkey in podman (integration) | ADR 0006 |
| Lint | `golangci-lint` + `go vet` | CI gate on every merge |
| cgo | `CGO_ENABLED=0` | MyGo desktop uses purego; cross-compilation stays trivial |
| Module | `github.com/barats/keyline` | Path stays stable whether the repo is private or public |

MyGo facts the design relies on (all verified in MyGo_Research.md): views run once and state
lives in `ui.Signal` / `ui.NewMemo`; goroutines reach the main thread via `Context.Post`;
`ui.List` is virtualized and exposes `Visible` / `MadeWhileShown` / `EndReached`; `ui.Table`
sorts under app control; `ui/editor` is a Zed-style virtualized code editor; menus are
`*mygo.MenuItem` templates with `Accelerator` strings; `mygo.Dialog.Message` supports
destructive buttons; `ui.Shortcut(ui.Cmd, …)` binds window-wide shortcuts; theming follows the
system with `mygo.Theme.SetSource` overrides.

## 2. Repository layout

```text
github.com/barats/keyline
├── cmd/keyline/main.go          # entry: app, menu, window, wiring
├── internal/
│   ├── app/                     # shell: window, menus, theme, settings, single-instance, logging
│   ├── redisdb/                 # the ONLY package that imports go-redis
│   │   ├── session.go           # Session: one per open profile; action goroutines + contexts
│   │   ├── scan.go              # SCAN pipeline, filter debounce, visible-range prefetch
│   │   ├── typed.go             # typed load/save per key type
│   │   └── tls.go               # TLS config builder
│   ├── store/                   # persistence
│   │   ├── profile.go           # profiles.json read/write
│   │   ├── settings.go          # settings.json
│   │   └── secrets_*.go         # keychain / libsecret / windows / file fallback
│   └── ui/                      # views; never imports go-redis (ADR 0003)
│       ├── connections/         # sidebar, connection editor, URI import
│       ├── browser/             # key list, filter, db selector
│       ├── inspector/           # per-type editors
│       ├── console/             # console panel
│       └── common/              # badges, dialogs, empty states, icons
├── docs/                        # this doc set
├── scripts/
│   └── dev-redis.sh             # podman helpers: up/down Redis 8 + Valkey for dev/test
└── LICENSE                      # MIT, added at scaffold
```

## 3. Domain model

### Profile (`profiles.json`)

```json
{
  "version": 1,
  "id": "uuid",
  "name": "staging",
  "mode": "direct",
  "addrs": ["127.0.0.1:6379"],
  "username": "",
  "db": 0,
  "tls": { "enabled": false, "server_name": "", "insecure_skip_verify": false },
  "secret_ref": "store:<profile-id>",
  "created_at": "…",
  "last_connected_at": "…",
  "last_error": ""
}
```

- `mode` accepts `direct` | `sentinel` | `cluster`; 0.1 creates and opens `direct` profiles
  only, and the editor labels the other two as coming in 0.2.
- `secret_ref` points at the OS secret store (service `keyline`, account = profile id). The
  plaintext fallback writes the password into `profiles.json` at `0600` and flips
  `secret_ref` to `file:<profile-id>` (ADR 0002).
- URI import: pasting `redis://[:pass@]host:port/db` or `rediss://…` pre-fills every field
  (scheme → TLS, path → db).

### Session (`redisdb.Session`)

One per open profile. Holds the go-redis client, a root context with cancel, scan state
(cursor, match, loaded rows, selection), and per-action child contexts. Guard rails live here:
the large-value guard and the visible-range prefetcher.

### Settings (`settings.json`)

| Setting | Default | Notes |
| --- | --- | --- |
| Theme override | system | `light` / `dark` / `system` |
| Scan count | 300 | `SCAN COUNT` |
| Large-value threshold | 1 MB or 10,000 elements | whichever hits first |
| Loaded-window cap | 200,000 rows | memory bound for the browser |
| Console gate | confirm on, block off | ADR 0005 |
| Confirm on delete | on | flush-class confirms cannot be disabled |
| Console history length | 500 | in-session |
| Forbid plaintext secrets | off | refuses the file fallback when on |

## 4. Concurrency model

1. The main thread owns the UI; MyGo handlers run there, and public MyGo calls are
   goroutine-safe.
2. Background goroutines (scans, loads, console commands) change state only through
   `Context.Post` into signals; nothing polls at idle.
3. Every UI action spawns a goroutine with a context derived from the session's. Switching the
   selected key cancels the load context; closing or switching a profile cancels the session
   context, which cancels every in-flight scan, load, and command under it.
4. Busy indicators are signals owned by the region (scan in flight, value loading).

## 5. Key browser data flow

1. Filter or db change → 300 ms debounce → cancel the previous scan goroutine.
2. `SCAN` with `COUNT 300` and `MATCH <pattern>`; a plain substring filter (no glob
   characters) is wrapped as `*substr*`. Batches append to the rows signal.
3. Each row: name, type (placeholder until filled), TTL (until filled). `ui.List` reports the
   visible range (`MadeWhileShown` / `Visible`); missing type/TTL for the visible range plus
   one viewport are fetched with `TYPE` + `PTTL` pipelined in chunks of 100.
4. `EndReached` continues the scan from the stored cursor ("load more"). The loaded window
   caps at 200,000 rows with a banner asking the user to refine the filter.
5. `⌘R` refreshes the current scan window and keeps the filter (cursor resets).
6. The db selector offers 0–15 for standalone profiles (`SELECT`); it stays hidden for the
   single-keyspace modes.
7. `RowLabel` type-ahead and `⌘K` focus-filter give the keyboard-first flow; `OnActivate`
   opens the inspector.

## 6. Value inspector

Common chrome: key name (copyable), type badge, `OBJECT ENCODING`, `MEMORY USAGE` when the
server supports it, TTL countdown refreshed per second, and copy-value / copy-key actions.

Before the first load of any value, the reported size (`STRLEN`, `LLEN`, `HLEN`, `SCARD`,
`ZCARD`) is checked against the threshold; over it, a confirmation offers to load anyway
(ADR 0005).

| Type | Load | Window | Edit operations (0.1) |
| --- | --- | --- | --- |
| String | `GET` | size guard | save via `SET … KEEPTTL` (TTL editable explicitly); raw / pretty-JSON / hex modes in `ui/editor` |
| Hash | `HSCAN` page 500 | load more | add / edit / delete fields (`HSET`, `HDEL`); sortable `ui.Table` |
| List | `LRANGE` 0–499 | load more | edit by index (`LSET`), push/pop (`LPUSH`, `RPUSH`, `LPOP`, `RPOP`), remove (`LREM`) |
| Set | `SSCAN` page 500 | load more | add / remove members (`SADD`, `SREM`) |
| Sorted set | `ZSCAN` page 500 | load more | add member, edit score (`ZADD`), remove (`ZREM`); rows sorted by score |
| Stream | — | — | deferred to 0.2; inspector shows `XLEN` and a placeholder |

Key operations in the browser and inspector: create key (type chooser → minimal editor),
rename (`RENAME` with an `EXPIES`-style collision check on the target name), delete
(`UNLINK`, confirmed), set or clear TTL (`EXPIRE` / `PERSIST`).

## 7. Console

- Single-line input (`ui.TextInput`); `Enter` runs, `up`/`down` walk in-session history (cap
  500, from settings). Multiline and persisted history are 0.2.
- Input is tokenized (quotes respected) and run through the session on the active connection
  and current db.
- Replies render as text: bulk strings raw, integers as numbers, nil as `(nil)`, arrays
  indented two spaces per level, errors inline in the danger color. Scrollback caps at 1,000
  entries.
- Dangerous-command gate per ADR 0005: `FLUSHDB` / `FLUSHALL` / `SHUTDOWN` require typing the
  command to confirm; `DEBUG` / `CONFIG SET` require a destructive-button confirm; the
  settings toggle blocks them outright when enabled.

## 8. UI composition

| Region | MyGo pieces |
| --- | --- |
| Main window | Horizontal `ui.Split` (sidebar | content); content splits vertically (top | console) |
| Sidebar | `ui.List` of saved profiles with status dots, groups, New Connection button |
| Connection editor | form fields (`ui.TextInput`, `ui.Toggle` for TLS), Test Connection, URI import |
| Browser | filter field, db selector, virtualized `ui.List`: type glyph (`ui.Icon`, Lucide set), name, TTL; type-ahead via `RowLabel` |
| Inspector | header chrome + per-type editor; hash/zset as sortable `ui.Table`; string in `ui/editor` |
| Console | collapsible bottom panel: input + scrollback |
| Menus | `App.SetMenu` template: File (New Connection ⌘N, Settings ⌘,), View (Toggle Console ⌘J, Refresh ⌘R), Help (About, Open Log) |
| Confirms | branded in-app `ui.Dialog` with the key mark and destructive buttons |
| Theme | follows the OS; `mygo.Theme.SetSource` applies the override |
| Icons | Lucide SVG set for cross-platform uniformity |

Empty and error states: no profiles → "New connection" call to action in the browser region;
empty keyspace → row count plus a hint to check the db index; scan in flight → visible
indicator; auth failure → last error shown inline in the sidebar.

## 9. Keyboard map

`ui.Shortcut` bindings; `CmdOrCtrl` makes each work with ⌘ on macOS and Ctrl elsewhere.
`ui.ShortcutText` renders the right glyphs per platform.

| Binding | Action |
| --- | --- |
| ⌘N | New connection |
| ⌘K | Focus filter |
| ⌘R | Refresh scan window |
| Enter / Esc | Open key / close editor |
| ⌘⌫ | Delete key (confirmed) |
| ⌘J | Toggle console |
| ⌘, | Settings |

Copy-key and copy-value bindings are fixed during the inspector milestone.

## 10. Storage locations

| Kind | macOS | Linux | Windows |
| --- | --- | --- | --- |
| Profiles + settings | `~/Library/Application Support/keyline/` | `${XDG_CONFIG_HOME:-~/.config}/keyline/` | `%APPDATA%\keyline\` |
| Log | `~/Library/Logs/keyline/keyline.log` | `${XDG_STATE_HOME:-~/.local/state}/keyline/keyline.log` | `%LOCALAPPDATA%\keyline\logs\keyline.log` |
| Passwords | Keychain | libsecret | Credential Manager |

Log is plain text at info level: connection attempts, connection errors, command failures.
Secrets and passwords are redacted. It rotates at 5 MB into one kept-aside file. Help → Open
Log reveals it in the OS file manager.

## 11. Single-instance

A lock socket (macOS/Linux) or named mutex (Windows) makes a second launch send "focus" to
the running app and exit; focus forwarding is best-effort on macOS in 0.1, with polish in 0.2.

## 12. Testing and verification

- **Unit** (default, no containers): `redisdb` against miniredis; `store` against temp dirs;
  the scan pipeline against a fake clock (debounce) and scripted miniredis replies.
- **Integration** (env-gated `KEYLINE_INTEGRATION=1`): Redis 8.x primary and Valkey 8.x
  secondary, started locally with `scripts/dev-redis.sh` (podman) and by service containers
  in CI.
- **CI** (GitHub Actions): `golangci-lint` + `go vet` + unit tests on a
  macOS/Linux/Windows matrix; integration job on Linux with service containers; smoke builds
  of `darwin/amd64`, `darwin/arm64`, `linux/amd64`, `linux/arm64`, `windows/amd64`.
- **Manual milestone pass**: connect → browse → filter → inspect → edit → delete → TTL →
  console (including a gated command), plus the empty/error states in §8, on this Mac; the
  owner dogfoods at milestone ends. Automated UI tests stay out of scope for 0.1 (ADR 0006);
  `ui.NewTester` remains available for a targeted smoke test if a regression demands one.

## 13. Milestones

Each milestone is demoable on its own and ends in a squash-merged feature branch with CI
green.

1. **Scaffold + connections** — module skeleton, CI, profile store, secret store, connection
   editor with URI import and Test Connection, direct + TLS connect, sidebar with status and
   last error. *Done when:* Keyline connects to a podman Redis with and without TLS and
   survives a bad password with a useful inline error.
2. **Key browser** — scan pipeline, virtualized list, filter debounce, db selector,
   type/TTL prefetch, load-more, empty states. *Done when:* a 100k+ keyspace scrolls without
   stutter and the filter restarts cleanly mid-scan.
3. **Inspector** — per-type editors, size guard, delete/rename/TTL. *Done when:* the daily
   loop (find → read → edit a hash field → set TTL) works without touching the console.
4. **Console** — input, history, reply rendering, dangerous-command gate. *Done when:* the
   gate blocks a `FLUSHALL` until typed confirmation.
5. **Shell** — menus, complete accelerator map, theme override, settings, single-instance,
   About, log, app icon (drafted for approval). *Done when:* every §9 binding works and the
   settings changes apply live.
6. **Packaging** — `v0.1.0` artifacts: macOS `.app` + dmg (ad-hoc signed), Linux binary +
   desktop entry + deb/rpm, Windows exe + NSIS; README with honestly measured startup/idle
   numbers from Apple Silicon and one Linux box. *Done when:* a fresh machine installs and
   runs the daily loop from the artifact.

Sentinel, Cluster, SSH tunnels, stream editor, and the rest of the v1.1 list start after 0.1
ships.

## 14. Packaging and identity

- App name **Keyline**; binary `keyline`; macOS bundle ID `cn.barats.keyline`.
- `mygo build` produces the platform artifacts; 0.1 ships unsigned/ad-hoc (no Apple Developer
  ID yet). Signing, notarization, and MyGo's delta auto-updater arrive with a certificate.
- Repo `barats/keyline` is **private** for now; the owner flips it public (MIT, README-led)
  when ready.
- Versioning: semver; first release `v0.1.0`.

## 15. Risks and watch items

- **MyGo beta churn** — pinned to `v1.0.0-beta.6`; upgrades at milestone boundaries with a
  changelog review; `docs/ui/migration.md` exists if the API moves.
- **Linux rendering** — needs GTK 4.14+ and Vulkan; CPU fallback covers odd setups; the CI
  matrix and the milestone-6 Linux measurement catch breakage early.
- **Vendor benchmarks** — startup/memory numbers are MyGo's own claims until Keyline measures
  its own at milestone 6.
- **Sort over huge loaded windows** — `ui.Table` sorting applies within the loaded-window cap
  only; the cursor order stays authoritative for pagination.
- **Secret-store quirks** — Linux without libsecret degrades to the 0600 file fallback with a
  visible warning (ADR 0002).

## Appendix A — Settled decisions (interview of 2026-12-08)

**Scope (0.1 = MVP bar)**: direct + TLS saved profiles; responsive SCAN browser; editors for
string, hash, list, set, zset; delete, TTL, rename; console with history and the
dangerous-command gate; dark/light theme. Sentinel, Cluster, SSH, and the stream editor move
to 0.2. English-only UI.

**Platform**: macOS primary and verified on this Mac; Linux/Windows cross-compiled in CI with
official artifacts once stable.

**Architecture**: MyGo pinned `v1.0.0-beta.6`; module `github.com/barats/keyline` with
`cmd/keyline` + `internal/{app,redisdb,store,ui}`; one `redisdb.Session` per profile that owns
cancellation, the size guard, and the scan pipeline; views never import go-redis.

**Scan pipeline**: debounce 300 ms; prefetch TYPE/TTL for visible + 1 viewport in chunks of
100; scan count 300; loaded-window cap 200,000 with cursor-preserving load-more.

**Editors**: value windows 500 elements (hash/zset/set/list), streams 100 entries when they
arrive in 0.2; large-value guard 1 MB / 10,000 elements.

**Safety**: UNLINK default; confirm gate on, full block opt-in; TLS skip-verify off and
labeled; secrets via OS store with 0600 fallback, warning, and a forbid toggle.

**Console (0.1)**: single line, in-session history 500, text replies, inline errors,
blocklist `FLUSHDB`/`FLUSHALL`/`DEBUG`/`SHUTDOWN`/`CONFIG SET`.

**Shell**: single-instance lock; storage per §10; empty states per §8; accelerators per §9;
bundle ID `cn.barats.keyline`; app icon drafted at the shell milestone for approval.

**Process**: design docs before code (this set); semver from `v0.1.0`; feature branches
squash-merged to `main` with CI green; golangci-lint + vet; plain imperative commits;
private repo until the owner open-sources it; verification per §12 (manual milestone pass +
unit/integration tests, no automated UI suite in 0.1).

**Testing**: miniredis default; Redis 8 primary + Valkey secondary via podman locally and
service containers in CI; integration env-gated.
