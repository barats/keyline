# Keyline — Technical Design (0.1)

Status: accepted 2026-12-08, from the design interview recorded in Appendix A; revised
2026-12-16 to match the built 0.1 (milestones 1–6 merged).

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
| Language | Go 1.27.4 | go.mod pins it; CI builds with `go-version-file: go.mod` |
| Redis | `github.com/redis/go-redis/v9` | Direct + TLS in 0.1; Sentinel/Cluster/SSH stored in the schema, gated to 0.2 |
| Secrets | OS secret store via pure-Go routes | Keychain CLI / libsecret D-Bus / Windows Credential Manager (ADR 0002) |
| Tests | miniredis (unit); Redis 8 + Valkey 8 + auth and TLS servers (integration) | ADR 0006 |
| Lint | `golangci-lint` + `go vet` | CI gate on every merge |
| Packaging | `mygo.json` + `go tool mygo build` | The MyGo CLI is pinned as a Go tool in go.mod; §14 owns identity and artifacts |
| cgo | `CGO_ENABLED=0` | MyGo desktop uses purego; cross-compilation stays trivial |
| Module | `github.com/barats/keyline` | Path stays stable whether the repo is private or public |

MyGo facts the design relies on (all verified in MyGo_Research.md): views run once and state
lives in `ui.Signal` / `ui.NewMemo`; goroutines reach the main thread via `Context.Post`;
`ui.List` is virtualized and exposes `Visible` / `MadeWhileShown` / `EndReached`; `ui.Table`
sorts under app control; `ui/editor` is a Zed-style virtualized code editor; menus are
`*mygo.MenuItem` templates with `Accelerator` strings; `ui.Shortcut(ui.Cmd, …)` binds
window-wide shortcuts; theming follows the system with theme-source overrides. Keyline draws
its confirms and its About window inside the app UI: the native `Dialog.Message` carries no
icon, so branded in-window dialogs replaced it (§8).

## 2. Repository layout

```text
github.com/barats/keyline
├── cmd/keyline/
│   ├── main.go                  # entry: app wiring, run, shutdown
│   └── e2e.go                   # automation plugin, behind the e2e build tag (§12)
├── internal/
│   ├── app/                     # shell: window, menu bar, single-instance, log
│   │   ├── app.go               # App: services, window options, run loop
│   │   ├── menu.go              # menu bar template (§8)
│   │   ├── instance.go          # focus forwarding for the second launch
│   │   ├── log.go               # rotating plain-text log (§10)
│   │   └── single_*.go          # lock socket / named mutex per platform
│   ├── redisdb/                 # the ONLY package that imports go-redis
│   │   ├── session.go           # Session: one per open profile; action goroutines + contexts
│   │   ├── scan.go              # Scanner: debounced SCAN, visible-range prefetch, load-more
│   │   ├── typed.go             # typed load/save per key type; key ops (rename, UNLINK, TTL)
│   │   ├── errors.go            # error classification (auth, TLS, closed, ...)
│   │   └── tls.go               # TLS config builder
│   ├── store/                   # persistence
│   │   ├── profile.go           # profiles.json read/write
│   │   ├── settings.go          # settings.json
│   │   ├── uri.go               # redis:// / rediss:// URI import parsing
│   │   └── secrets*.go          # shared core + keychain / libsecret / windows backends
│   └── ui/                      # one flat package; never imports go-redis (ADR 0003)
│       ├── root.go              # Root: sidebar | tabbed main, overlays, Esc cascade, shortcuts
│       ├── state.go             # State: shared signals, profiles, tabs, settings
│       ├── tabs.go              # TabMemory: per-tab filter, scope, open key, console scrollback
│       ├── sidebar.go           # tree: connections → DBs → prefix folders → keys
│       ├── home.go              # connections home shown when no tab is open
│       ├── workspace.go         # browser | inspector split, bottom strip
│       ├── sheet.go             # connection editor sheet (new + edit, URI import)
│       ├── inspector.go         # inspector chrome and per-type editors
│       ├── inspector_state.go   # inspector signals and actions (load, save, TTL, rename)
│       ├── console.go           # console drawer: scrub header, scrollback, input
│       ├── console_backend.go   # tokenizer, run loop, reply formatting, dangerous gate
│       ├── settings.go          # settings window
│       ├── about.go             # branded About window
│       ├── confirm.go           # branded confirmation dialogs
│       ├── brand.go             # brand mark: the key tile behind About and the confirms
│       ├── kit.go               # shared controls: buttons, fields, segmented, pills, palette, themes
│       ├── icons.go             # embedded Lucide SVGs + the key mark (icons/)
│       └── layout.go            # layout constants
├── docs/                        # this doc set + adr/0001…0006
├── resources/icon.png           # 1024px app icon for the packaged bundles
├── scripts/
│   └── dev-redis.sh             # podman helpers: Redis 8, Valkey 8, auth and TLS servers
├── .github/workflows/           # ci.yml (lint, unit, integration, smoke builds) + release.yml
├── mygo.json                    # app identity and packaging config (§14)
├── README.md                    # install, build, measured startup/idle numbers
└── LICENSE                      # MIT, added at scaffold
```

The `ui` views grew as one flat package. The milestone-3 redesign replaced the sketched
subpackage split wholesale (the old connections/browser/inspector/console subpackages never
shipped), and the views share the app palette, the kit controls and the State signals as one
product surface. The ADR 0003 rule survives unchanged: `internal/ui` never imports go-redis.
`.certs/` holds locally generated TLS fixtures from `scripts/dev-redis.sh` and is gitignored.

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
  "password": "",
  "created_at": "…",
  "last_connected_at": "…",
  "last_error": ""
}
```

- `mode` accepts `direct` | `sentinel` | `cluster`; 0.1 creates and opens `direct` profiles
  only, and the editor offers direct mode alone.
- `secret_ref` points at the OS secret store (service `keyline`, account = profile id). The
  plaintext fallback writes the password into `profiles.json` at `0600` and flips
  `secret_ref` to `file:<profile-id>`; `password` carries it only in that fallback and is
  omitted otherwise (ADR 0002).
- URI import: pasting `redis://[:pass@]host:port/db` or `rediss://…` pre-fills every field
  (scheme → TLS, path → db); the sheet offers it behind "Import from URI…".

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
3. Each row: name, type pill (placeholder until filled), TTL and size (until filled).
   `ui.List` reports the visible range (`MadeWhileShown` / `Visible`); missing type/TTL/size
   for the visible range plus one viewport are fetched with `TYPE` + `PTTL` + `MEMORY USAGE`
   pipelined in chunks of 100.
4. `EndReached` continues the scan from the stored cursor ("load more"). The loaded window
   caps at 200,000 rows with a banner asking the user to refine the filter.
5. `⌘R` refreshes the current scan window and keeps the filter (cursor resets).
6. The sidebar tree lists DB 0–15 for standalone and sentinel profiles (`SELECT`); cluster
   profiles show their single keyspace. Selecting a tree node switches the scan to that db.
7. `RowLabel` type-ahead and `⌘K` focus-filter give the keyboard-first flow; `OnActivate`
   opens the inspector.

## 6. Value inspector

Common chrome: key name (copyable) with a close action, type badge, and one meta line with
`OBJECT ENCODING`, `MEMORY USAGE` when the server supports it, the value's size and the TTL
countdown refreshed per second; Rename, TTL and Delete actions sit under it.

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

Key operations in the browser and inspector: create key (name and type in a panel,
collision-checked against the server; the first edit creates it), rename (`RENAME` with an
`EXISTS` collision check on the target name), delete (`UNLINK`, confirmed), set or clear TTL
(`EXPIRE` / `PERSIST`).

## 7. Console

- Single-line input (`ui.TextInput`); `Enter` runs, `up`/`down` walk in-session history (cap
  500, from settings). Multiline and persisted history are 0.2.
- Input is tokenized (quotes respected) and run through the session on the active connection
  and current db.
- Replies render as text: bulk strings raw, integers as numbers, nil as `(nil)`, arrays
  indented two spaces per level, errors inline in the danger color. The scrollback trims to
  the console-history setting (default 500).
- Dangerous-command gate per ADR 0005: `FLUSHDB` / `FLUSHALL` / `SHUTDOWN` require typing the
  command to confirm; `DEBUG` / `CONFIG SET` require a destructive-button confirm; the
  settings toggle blocks them outright when enabled.

## 8. UI composition

| Region | MyGo pieces |
| --- | --- |
| Main window | Hidden title bar with drag strips; horizontal `ui.Split` (tree sidebar, collapsible, 240–360 \| tabbed main); overlays live inside main |
| Sidebar | Tree of saved connections → DBs → prefix folders → keys, with status dots and per-db counts; New Connection and Settings actions |
| Main area | One tab per open connection (the workspace remounts per active tab); the connections home shows when no tab is open |
| Connection editor | Sheet over main: Server / Authentication / Security sections, Name, Host + Port fields, Database, Import from URI, TLS switch; pinned footer with Test Connection and its status, Cancel, Save (Delete Connection when editing) |
| Browser | filter field, New key, refresh, virtualized `ui.List`: type pill (`ui.Icon`, Lucide set), name, TTL, size; type-ahead via `RowLabel` |
| Inspector | header chrome + per-type editor; hash/zset as sortable `ui.Table`; string in `ui/editor` with a Raw/JSON/Hex segmented control |
| Console | drawer over the workspace with a scrub-to-resize header: scrollback + input + clear |
| Menus | `App.SetMenu` template: app menu (About Keyline), File (New Connection ⌘N, Settings… ⌘,), Edit (platform roles), View (Toggle Console ⌘J, Refresh ⌘R), Help (Open Log) |
| Confirms | branded in-window dialogs with the key mark; Enter stays off the destructive action; Esc cancels |
| Theme | follows the OS; the Settings window pins light or dark, or returns to system |
| About | branded About window (native alerts carry no icon) |
| Icons | Lucide SVG set + Keyline's key mark, embedded from `internal/ui/icons/` |

Empty and error states: no profiles → the connections home with a "New connection" call to
action; empty keyspace → "Nothing in DB n" and a hint; scan in flight → visible indicator;
auth failure → the sidebar row's dot turns danger and the connections home shows the last
error inline on the row.

## 9. Keyboard map

The menu bar carries ⌘N, ⌘R, ⌘J and ⌘, (menu accelerators); the window-only bindings below
run through `ui.Shortcut`. `CmdOrCtrl` makes each work with ⌘ on macOS and Ctrl elsewhere;
`ui.ShortcutText` renders the right glyphs per platform.

| Binding | Action |
| --- | --- |
| ⌘N | New connection |
| ⌘K | Focus filter |
| ⌘R | Refresh scan window |
| ⌘W | Close the active tab |
| Ctrl+Tab | Cycle to the next tab |
| ⌘1–⌘9 | Select tab n |
| Enter | Open the selected key; confirm the focused field |
| Esc | Cascade: confirm → editor sheet → create-key panel → console gate → console → inspector |
| ⌘⌫ | Delete key (confirmed) |
| ⌘J | Toggle console |
| ⌘, | Settings |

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
- **Integration** (env-gated `KEYLINE_INTEGRATION=1`): Redis 8.x primary, Valkey 8.x
  secondary, an auth-required Redis and a TLS-only Redis with a self-signed certificate,
  started locally with `scripts/dev-redis.sh` (podman) and by service containers plus
  sidecar containers in CI (`KEYLINE_AUTH_ADDR`, `KEYLINE_TLS_ADDR`).
- **UI** (default, no display needed): view-level tests drive `State` through `ui.NewTester`
  (smoke, console, inspector, and regression tests for the polish work), per the smoke-test
  carve-out ADR 0006 kept open. The `automation` plugin rides behind the `e2e` build tag
  (`cmd/keyline/e2e.go`): an `MYGO_AUTOMATION` socket lets a driver script read the real
  app's UI, act on it and capture windows for the manual passes.
- **CI** (GitHub Actions, `ci.yml`): `golangci-lint` + `go vet` + unit tests on a
  macOS/Linux/Windows matrix; integration job on Linux with Redis, Valkey, auth and TLS
  containers; smoke builds of every release target.
- **Manual milestone pass**: connect → browse → filter → inspect → edit → delete → TTL →
  console (including a gated command), plus the empty/error states in §8, on this Mac; the
  owner dogfoods at milestone ends, driven through the automation socket where it helps.

## 13. Milestones

Each milestone is demoable on its own and ends in a feature branch merged to `main` with CI
green. Milestones 1–6 are merged to `main` as of 2026-12-16; 0.1 polish continues on `fix/*`
branches.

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
   About, log, app icon. *Done when:* every §9 binding works and the settings changes apply
   live.
6. **Packaging** — `v0.1.0` artifacts: macOS `.app` + dmg (ad-hoc signed), Linux deb/rpm/
   tarballs + install script, Windows NSIS installers; README with honestly measured
   startup/idle numbers from Apple Silicon and one Linux box. *Done when:* a fresh machine
   installs and runs the daily loop from the artifact.

Sentinel, Cluster, SSH tunnels, stream editor, and the rest of the v1.1 list start after 0.1
ships.

## 14. Packaging and identity

- `mygo.json` owns the identity: name **Keyline**, identifier `cn.barats.keyline`, version
  `0.1.0`, output in `build/`, Linux command `keyline` with native-UI packaging (no webview),
  macOS 12.0 floor, Windows display name. The binary is `keyline`.
- `go tool mygo build` produces the platform artifacts; the MyGo CLI rides in go.mod as a Go
  tool, so no separate install is needed. `release.yml` fires on `v*` tags, checks the tag
  against `mygo.json`'s version, and uploads the macOS universal dmg, the Linux amd64/arm64
  deb/rpm/tarballs + `install.sh`, and the Windows amd64/arm64 NSIS installers to a draft
  GitHub release.
- 0.1 ships ad-hoc signed on macOS and unsigned on Windows (no certificates yet). Signing,
  notarization, and MyGo's delta auto-updater arrive with a certificate.
- Repo `barats/keyline` is **private** for now; the owner flips it public (MIT, README-led)
  when ready.
- Versioning: semver; first release `v0.1.0`.

## 15. Risks and watch items

- **MyGo beta churn** — pinned to `v1.0.0-beta.6`; upgrades at milestone boundaries with a
  changelog review; MyGo ships `docs/ui/migration.md` if the API moves.
- **Linux rendering** — needs GTK 4.14+ and Vulkan; CPU fallback covers odd setups; the CI
  matrix and the milestone-6 Linux measurement catch breakage early.
- **Vendor benchmarks** — settled: the README carries Keyline's own measured startup and
  idle numbers (164 ms macOS / 36 ms Linux median startup; 105–119 MB / 61 MB idle RSS,
  taken 2026-12-15).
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

**Process**: design docs before code (this set); semver from `v0.1.0`; feature branches merged
to `main` with CI green; golangci-lint + vet; plain imperative commits; private repo until
the owner open-sources it; verification per §12 (manual milestone pass + unit/integration
tests, with view-level tests and the e2e automation harness as §12 describes).

**Testing**: miniredis default; Redis 8 primary + Valkey secondary + auth and TLS servers
via podman locally and containers in CI; integration env-gated.
