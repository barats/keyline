# Keyline — Technical Design (0.3)

Status: accepted 2026-12-08, from the design interview recorded in Appendix A; revised
2026-12-16 to match the built 0.1 (milestones 1–6 merged); revised 2026-12-18 for v0.2
(redesign and daily-loop depth), from the interview recorded in Appendix B, and shipped;
revised 2026-12-18 for v0.3 (Streams, Tools and Data) from the scope recorded in
Appendix C, and shipped. The delivery plans live in [v0.2_Plan.md](./v0.2_Plan.md) and
[v0.3_Plan.md](./v0.3_Plan.md).

Companion documents:

- [Product_Design.md](./Product_Design.md) — product vision, scope, and feature list. It owns
  *what* Keyline is; this document owns *how*.
- [v0.2_Plan.md](./v0.2_Plan.md) and [v0.3_Plan.md](./v0.3_Plan.md) — the v0.2 and v0.3
  shipped scopes, PR breakdowns, and verification checklists.
- [adr/0001](./adr/0001-native-ui-with-mygo.md) … [adr/0006](./adr/0006-testing-strategy.md) —
  the architecture decisions and their trade-offs. The v0.2/v0.3 UI choices are reversible
  design decisions and revise this document in place rather than adding a new ADR.
- [MyGo_Research.md](./MyGo_Research.md) — verified facts about the UI framework (fetched
  2026-12-08).

## 1. Stack and toolchain

| Layer | Choice | Notes |
| --- | --- | --- |
| UI | MyGo `ui` package (native, GPU-drawn) | Pinned `v1.0.0-beta.6`; the v0.2 redesign stays on the pin unless a missing primitive blocks it (Appendix B) |
| Language | Go 1.27.4 | go.mod pins it; CI builds with `go-version-file: go.mod` |
| Redis | `github.com/redis/go-redis/v9` | Direct + TLS; v0.3 adds streams, tool/admin reads and optional RedisJSON via the same client; Sentinel/Cluster/SSH stored in the schema, gated post-v0.3 |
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
│   │   ├── stream.go            # v0.3: stream windows, XADD/XDEL/XTRIM, groups, consumers, pending
│   │   ├── tools.go             # v0.3: INFO replication/memory, slow log, memory scan, pub/sub
│   │   ├── data.go              # v0.3: JSON capability probe/load/save, export/import, duplicate
│   │   ├── errors.go            # error classification (auth, TLS, closed, ...)
│   │   └── tls.go               # TLS config builder
│   ├── store/                   # persistence
│   │   ├── profile.go           # profiles.json read/write
│   │   ├── settings.go          # settings.json (versioned from v0.2)
│   │   ├── console_history.go   # console_history.json per-profile history (v0.2)
│   │   ├── migrate.go           # version detection, backup-before-rewrite, migrations (v0.2)
│   │   ├── uri.go               # redis:// / rediss:// URI import parsing
│   │   └── secrets*.go          # shared core + keychain / libsecret / windows backends
│   └── ui/                      # one flat package; never imports go-redis (ADR 0003)
│       ├── root.go              # Root: sidebar | tabbed main, overlays, Esc cascade, shortcuts
│       ├── state.go             # State: shared signals, profiles, tabs, settings
│       ├── tabs.go              # TabMemory: per-tab filter, scope, open key, console scrollback
│       ├── sidebar.go           # connections → DBs only (v0.2)
│       ├── home.go              # connections home shown when no tab is open
│       ├── workspace.go         # three-pane workspace: browser | inspector, bottom strip, docked console
│       ├── browser.go           # v0.2: key table, List | Folders, sort, multi-select, bulk bar
│       ├── palette.go           # v0.2: ⌘P command palette
│       ├── sheet.go             # connection editor sheet (new + edit, URI import)
│       ├── inspector.go         # inspector chrome and per-type editors
│       ├── inspector_state.go   # inspector signals and actions (load, save, TTL, rename)
│       ├── streams.go           # v0.3: stream editor, groups, consumers, pending
│       ├── tools.go             # v0.3: Tools panel (slow log, pub/sub, memory) and replica chip
│       ├── data.go              # v0.3: RedisJSON editor, export/import preview, duplicate key
│       ├── console.go           # docked console drawer: resize handle, scrollback, multiline input
│       ├── console_backend.go   # tokenizer, run loop, reply formatting, dangerous gate, history
│       ├── settings.go          # settings window
│       ├── about.go             # branded About window
│       ├── confirm.go           # branded confirmation dialogs (incl. bulk delete and bulk TTL)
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
The v0.2 additions (`browser.go`, `palette.go`, `store/console_history.go`, `store/migrate.go`)
follow the same flat-package layout; the exact file split can move as long as the package
boundary and signal ownership stay as described here. `.certs/` holds locally generated TLS
fixtures from `scripts/dev-redis.sh` and is gitignored.

## 3. Domain model

### Profile (`profiles.json`)

```json
{
  "version": 1,
  "profiles": [
    {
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
  ]
}
```

`profiles.json` stays at version 1 in v0.2 (no field changes); the migration loader still
accepts it and backs it up before any rewrite.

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

v0.2 writes `"version": 2`. Version 1 files (no version field) load with defaults for the
new fields; the old file is copied to `settings.json.v1.bak` before the first rewrite.
v0.3 adds no settings fields and keeps the schema at version 2: tools limits and caps are
constants in `redisdb`/`ui`, not settings.

| Setting | Default | Notes |
| --- | --- | --- |
| Version | 2 | schema version, written from v0.2 |
| Theme override | system | `light` / `dark` / `system` |
| Scan count | 300 | `SCAN COUNT` |
| Large-value threshold | 1 MB or 10,000 elements | whichever hits first |
| Loaded-window cap | 200,000 rows | memory bound for the browser |
| Console gate | confirm on, block off | ADR 0005 |
| Confirm on delete | on | flush-class confirms cannot be disabled |
| Console history length | 500 | cap for the persisted per-profile history |
| Forbid plaintext secrets | off | refuses the file fallback when on |
| Console height | 220 px | docked console drawer height, remembered (v0.2) |
| Inspector width | 380 px | right-pane width, remembered (v0.2) |

### Console history (`console_history.json`)

Written at `0600` next to `profiles.json` as a map of profile id to an ordered list of
commands (oldest first), capped at `console_history` entries per profile (oldest trimmed on
append). Loaded when a profile's session opens; saved on command completion and on quit.
Commands can carry sensitive values, so the file is never logged and never leaves the app
data directory. Missing or malformed history degrades to an empty history with a log line,
never a blocked startup.

### Migration and backups (v0.2)

`store/migrate.go` owns forward migration for `profiles.json` and `settings.json`:

1. Read the file and detect its schema version (absent `version` on settings means 1;
   profiles are version 1).
2. If the version is older than current, copy the original bytes to
   `<name>.v<old>.bak` (0600) in the same directory before writing anything.
3. Migrate in memory, write the new file atomically, and log the migration at info level.
4. Unknown/newer versions are refused with a visible error rather than overwritten.
5. Console history is not migrated: a missing, malformed or newer-version file degrades to
   an empty history with a log line, and is only rewritten on the next saved command.

Downgrade is unsupported: 0.1 reading a v0.2 settings file ignores the new fields, which is
acceptable for pre-1.0.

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
6. The sidebar lists DB 0–15 for standalone and sentinel profiles (`SELECT`); cluster
   profiles show their single keyspace. Selecting a database switches the scan to it. The
   sidebar no longer holds keys or prefix folders (v0.2).
7. **List | Folders mode** (v0.2). List is the flat table with Type, Key, TTL and Size
   columns. Folders groups the loaded rows by the first `:`-separated prefix segment (keys
   without `:` stay at the root) with counts; clicking a group sets the tab's scope and
   drills in, showing a breadcrumb and scope chip. The filter still applies inside a scope.
   Both modes read the same scanner rows and follow the same cursor for load-more; the
   loaded-window cap applies to both.
8. **Sorting** (v0.2). Clicking a column header sorts the loaded rows by key, type, TTL or
   size (ascending/descending); the cursor order stays authoritative for pagination, so the
   table shows a subtle "sorted within loaded keys" hint while a sort is active. Sort resets
   on filter change, database change and refresh. Sorting never triggers a server scan.
9. **Multi-select** (v0.2). The selection is a set of key names beside the scanner's single
   selected row. Cmd/Ctrl+click toggles a row, Shift+click selects the visible range from
   the anchor, Cmd/Ctrl+A selects all loaded rows (bounded by the loaded-window cap). Esc
   clears the selection when more than one row is selected. Selection clears on filter
   change, database change and refresh. While multi-selected, the toolbar's right side
   becomes a contextual bar: "N selected · Set TTL · Copy names · Delete · Clear".
   - Bulk delete confirms with the count (not typed), then pipelines `UNLINK` in chunks and
     reports partial failures inline.
   - Bulk TTL opens a small input dialog (seconds, or "clear" for `PERSIST`), validates it,
     and pipelines `EXPIRE` / `PERSIST` in chunks with inline error reporting.
   - Copy names copies one key per line to the clipboard.
10. **Command palette** (v0.2). ⌘P searches actions, connections, databases and the loaded
    rows of the active tab. It reads loaded rows only and never starts its own scan;
    selecting a key opens it in the inspector.
11. `RowLabel` type-ahead and `⌘K` focus-filter give the keyboard-first flow; `OnActivate`
    opens the inspector.

## 6. Value inspector

The inspector is a full-height right pane beside the browser, resizable by a drag split
with remembered width (`settings.inspector_width`, clamped to 280–760 and to the window).
It opens on a single selected key or the create-key panel; closing it returns the browser
to full width.

Common chrome (v0.2): copyable key name with a close action, type badge, one meta line with
`OBJECT ENCODING`, `MEMORY USAGE` when the server supports it, the value's size and the TTL
countdown refreshed per second; Rename, TTL and Delete actions sit under it.

Before the first load of any value, the reported size (`STRLEN`, `LLEN`, `HLEN`, `SCARD`,
`ZCARD`) is checked against the threshold; over it, a confirmation offers to load anyway
(ADR 0005).

Editing model (v0.2): every table edit commits to Redis immediately on confirm (click or
Enter opens the cell, Enter/blur commits) with visible pending and error feedback on the
row; add-row is inline at the end of the table, delete is per row (confirmed for bulk only
when asked). Only the string editor stages behind an explicit Save button.

| Type | Load | Window | Edit operations (v0.2) |
| --- | --- | --- | --- |
| String | `GET` | size guard | save via `SET … KEEPTTL` (TTL editable explicitly); Raw / JSON / Hex modes in `ui/editor`; JSON mode pretty-prints and offers a tree/pretty toggle when the value parses as JSON |
| Hash | `HSCAN` page 500 | load more | inline add / edit / delete fields (`HSET`, `HDEL`); sortable `ui.Table` |
| List | `LRANGE` 0–499 | load more | inline edit by index (`LSET`), push/pop (`LPUSH`, `RPUSH`, `LPOP`, `RPOP`), remove (`LREM`) |
| Set | `SSCAN` page 500 | load more | inline add / remove members (`SADD`, `SREM`) |
| Sorted set | `ZSCAN` page 500 | load more | inline add member, edit score (`ZADD`), remove (`ZREM`); rows sorted by score |
| Stream | `XREVRANGE` window 100 (v0.3) | Load older from oldest ID | add entry (`XADD`, auto `*` or explicit ID, field/value rows); delete entry (`XDEL`, confirmed); trim (`XTRIM MAXLEN` / `MINID`, confirmed); meta line shows `XLEN`; consumer groups below (see below) |
| JSON (`ReJSON-RL` / `json`, v0.3) | `JSON.GET` root when module probed present | size guard via memory/bytes | tree/pretty view; explicit Save validates JSON then `JSON.SET key $ …`; Rename/TTL/Delete unchanged |

Key operations in the browser and inspector: create key via the type-aware panel — name,
type, optional TTL and a type-specific starting entry (string value; hash field + value;
list item; set member; zset member + score; from v0.3 stream field + value, and JSON value
when RedisJSON is present). Confirming with a starting entry creates the key atomically
(`SET`/`HSET`/`RPUSH`/`SADD`/`ZADD`/`XADD`/`JSON.SET` + optional `EXPIRE`,
collision-checked) and opens the inspector; confirming with an empty entry keeps the
pending-key flow (collision-checked against the server, first edit creates it). Rename
(`RENAME` with an `EXISTS` collision check on the target name), delete (`UNLINK`,
confirmed), set or clear TTL (`EXPIRE` / `PERSIST`) unchanged. From v0.3 the inspector also
offers Duplicate (`COPY`, target-name prompt, collision-checked; §16).

### Streams (v0.3)

The stream editor replaces the v0.2 placeholder in `streamEditor`:

- **Entries.** The first window is 100 entries newest-first (`XREVRANGE key + - COUNT 100`);
  Load older continues below the oldest loaded ID (100 per page) until no entries remain.
  Each entry row shows the stream ID, its timestamp derived from the ID's milliseconds,
  and its field/value pairs in a compact two-column list. The meta line's `XLEN` count is
  unchanged, and the large-value guard uses the same element threshold on `XLEN` and the
  memory threshold on `MEMORY USAGE`.
- **Add entry.** A composer offers field/value rows and an ID field: empty or `*` asks
  Redis for an auto ID, anything else is passed verbatim for Redis to validate. `XADD`
  errors (bad ID, wrong type, deleted key) show inline; success reloads the newest window
  or merges the returned ID at the top. Fields are required (at least one pair).
- **Delete and trim.** Deleting an entry uses `XDEL` and confirms per the confirm-on-delete
  setting. Trim opens a small form choosing `MAXLEN` or `MINID`, the threshold value and
  an optional approximate (`~`) flag; `XTRIM` runs after a confirmation naming the rule and
  value (trim destroys entries and cannot be undone).
- **Consumer groups.** A collapsible section under the entries lists `XINFO GROUPS`
  (name, consumers, pending, last-delivered ID, and `entries-read`/`lag` when reported).
  Selecting a group shows `XINFO CONSUMERS` (name, pending, idle, inactive when reported)
  and a pending summary plus pages of 100 entries from `XPENDING` with ID, consumer,
  delivery count and idle time. Group actions: Create group (name, start at `0`/`$`/explicit
  ID, `XGROUP CREATE`), Delete group (`XGROUP DESTROY`, confirmed), ACK a single or
  selected pending entry (`XACK`), and reset last-delivered ID (`XGROUP SETID`, confirmed).
  Missing stream/group errors and unsupported `XINFO` fields degrade inline; no group list
  load is automatic beyond opening the stream.
- Group create, pending loads, ack/setid/delete and entry operations run as cancelable
  session actions; the stream window and group detail are signals reset on key switch like
  the other editors. Creating a stream key with a starting entry uses `XADD key * field
  value`; an empty starting entry opens the pending inspector and the first Add entry
  creates the key.

### RedisJSON and data workflows (v0.3)

- **Capability probe.** `Session` probes `COMMAND INFO JSON.GET` (falling back to
  `MODULE LIST` scanning for ReJSON/json) once after connect, caches the bool until the
  session reconnects, and exposes it to the UI. The browser/type glyph inspects `TYPE` and
  maps `ReJSON-RL` or `json` to the display type `json` only when the probe is true; when
  the module is absent JSON keys are not offered or clickable as editable values beyond
  the existing meta header.
- **Inspector.** JSON keys load `JSON.GET key` at the root (size guard on bytes/memory),
  render through the existing JSON pretty/tree view, and edit behind an explicit Save:
  validate with `encoding/json` first, then `JSON.SET key $ <value>`; TTL is untouched and
  errors stay inline. The create-key panel adds `json` with a default `{}` starting value
  only when the probe is true.
- **Export.** Selecting one or more keys exposes Export… (bulk bar, inspector, File menu and
  palette). The action runs off the main thread, collects full values with paged scans
  (HSCAN/SSCAN/ZSCAN loops, LRANGE pages, XRANGE pages, JSON.GET), applies the large-value
  guard before reading over-threshold keys, builds the v1 document (§16), refuses files
  above 64 MiB, and writes atomically at `0600` through the native Save dialog. Unsupported
  module types are skipped and named in the result summary; the UI warns the file contains
  key values and neither the file nor its values enter the log.
- **Import.** File menu/palette Import keys… opens the native Open dialog, parses and
  validates off-thread, and shows a preview sheet with key names, types, TTLs and existing
  collisions. Existing keys are skipped by default; overwriting requires toggling the
  option and confirming a dialog that names the overwrite count. On confirm, supported
  keys are created/replaced with type-appropriate commands and relative TTLs with
  `PEXPIRE`; invalid files write nothing; unsupported types/modules and per-key failures
  are reported, followed by an imported/skipped/failed summary.
- **Duplicate.** Duplicate (inspector header action and palette) prompts for a target name
  prefilled `<key>-copy`, checks `EXISTS`, then runs `COPY key target` so type, encoding,
  value and TTL survive for every type including streams and JSON; success refreshes the
  scan window and opens the copy. Pre-6.2 servers without `COPY` get a clear error; bulk
  duplicate is out of v0.3.

## 7. Console

- Docked bottom drawer spanning the full workspace width below browser and inspector;
  toggled by ⌘J and the bottom-strip CLI button (v0.2).
- Drag-resizable by its handle, clamped to sensible min/max, height persisted as
  `settings.console_height` and restored on launch.
- Multiline input: `Enter` runs, `Shift+Enter` inserts a newline. The tokenizer treats
  newlines as whitespace outside quotes, so a multi-line command runs as one Redis command.
- History: per-profile, persisted to `console_history.json` (capped at the
  `console_history` setting, oldest trimmed); `Up`/`Down` walk it in the input. History is
  saved on each completed run and on quit; malformed history degrades to empty.
- Input is tokenized (quotes respected) and run through the session on the active connection
  and current db.
- Replies render as text: bulk strings raw, integers as numbers, nil as `(nil)`, arrays
  indented two spaces per level, errors inline in the danger color. The scrollback trims to
  the console-history setting (default 500); the header carries Clear for the scrollback.
- Dangerous-command gate per ADR 0005: `FLUSHDB` / `FLUSHALL` / `SHUTDOWN` require typing the
  command to confirm; `DEBUG` / `CONFIG SET` require a destructive-button confirm; the
  settings toggle blocks them outright when enabled.

## 8. UI composition

| Region | MyGo pieces |
| --- | --- |
| Main window | Hidden title bar with drag strips; horizontal `ui.Split` (sidebar, collapsible, 240–360 \| tabbed main); overlays live inside main |
| Visual system | Refined palette and type scale in `kit.go`: sans UI text, monospace for keys/values/numbers, warm neutral palette, red accent, consistent radii/elevation, distinct hover/selected/focus states, one fixed density, OS-following light/dark with Settings override |
| Sidebar | Flat list of saved connections (status dot, name, inline last error, hover edit action); active connection expands one level to DB 0–15 with key counts (single keyspace for cluster); footer Settings + version; no keys or prefix folders (v0.2) |
| Main area | One tab per open connection (the workspace remounts per active tab); the connections home shows when no tab is open |
| Connection editor | Sheet over main: Server / Authentication / Security sections, Name, Host + Port fields, Database, Import from URI, TLS switch; pinned footer with Test Connection and its status, Cancel, Save (Delete Connection when editing) |
| Browser | Toolbar: filter field, List \| Folders segmented control, New key, refresh, and the contextual bulk bar while multi-selected. List: virtualized `ui.List` table with clickable Type/Key/TTL/Size headers and a local-sort hint; Folders: prefix group rows with counts, breadcrumb and scope chip; type-ahead via `RowLabel` |
| Inspector | Full-height resizable pane: header chrome, meta line, actions, per-type editor; hash/zset as sortable `ui.Table`; string in `ui/editor` with Raw/JSON/Hex and JSON tree toggle; v0.3 stream entry table + group/consumer/pending sections, JSON tree/pretty editor, Duplicate action |
| Tools (v0.3) | In-window overlay sheet over the workspace with Slow log / Pub/Sub / Memory tabs; scoped to the active tab's session and database; opened from a Tools button in the context header, View menu and palette; Esc closes; tab/DB/profile changes close it |
| Context header (v0.3) | Existing keys/memory chips plus a read-replica chip (`primary · N replicas` or `replica · host:port`, danger when link down), refreshed on connect/refresh only |
| Data dialogs (v0.3) | Import preview sheet (file summary, collisions, skip/overwrite option, confirm); duplicate-name prompt; export/import use native `mygo.Dialog.Save`/`Open` with a result summary toast/report |
| Console | Docked bottom drawer spanning the workspace: resize handle, header with Clear, scrollback, multiline input; height remembered |
| Command palette | Modal overlay over main (⌘P): search field, grouped results for Actions, Connections, Databases, Keys (loaded window); arrow keys move, Enter runs, Esc closes |
| Create-key panel | Modal panel with name, type, optional TTL and type-specific starting entry; collision check; confirm creates and opens the inspector, or opens a pending key when empty |
| Menus | `App.SetMenu` template: app menu (About Keyline), File (New Connection ⌘N, Import Keys…, Export Selected Keys…, Settings… ⌘,), Edit (platform roles), View (Command Palette ⌘P, Toggle Console ⌘J, Refresh ⌘R, Tools → Slow Log / Pub/Sub / Memory), Help (Open Log) |
| Confirms | Branded in-window dialogs with the key mark; Enter stays off the destructive action; Esc cancels; bulk delete names the count; bulk TTL uses a small input dialog; v0.3 stream delete/trim, group delete/setid, slow-log reset and import overwrite confirmations follow the same pattern |
| Theme | follows the OS; the Settings window pins light or dark, or returns to system |
| About | branded About window (native alerts carry no icon) |
| Icons | Lucide SVG set + Keyline's key mark, embedded from `internal/ui/icons/` |

Empty and error states: no profiles → the connections home with a "New connection" call to
action; empty keyspace → "Nothing in DB n" and a hint; scan in flight → visible indicator;
auth failure → the sidebar row's dot turns danger and shows the last error inline; empty
folder or filter scope → a scoped empty state with a clear-scope action; migration failure →
visible error naming the file and backup, never a silent overwrite. v0.3 adds: empty
stream → empty entries with an Add entry action; deleted stream/group by another client →
inline notice and close/refresh; no slow-log entries; CONFIG/MEMORY USAGE/XINFO fields
unavailable → inline explanation or hidden field; subscriber connection failure → inline
error with Stop/Retry start; RedisJSON absent → JSON type/actions hidden; malformed or
oversized import file → error before any write; unsupported import type or duplicate target
collision → per-key error in the preview/summary.

## 9. Keyboard map

The menu bar carries ⌘N, ⌘R, ⌘J, ⌘P and ⌘, (menu accelerators); the window-only bindings
below run through `ui.Shortcut`. `CmdOrCtrl` makes each work with ⌘ on macOS and Ctrl
elsewhere; `ui.ShortcutText` renders the right glyphs per platform.

| Binding | Action |
| --- | --- |
| ⌘N | New connection |
| ⌘K | Focus filter |
| ⌘P | Open command palette (v0.2) |
| ⌘R | Refresh scan window |
| ⌘W | Close the active tab |
| Ctrl+Tab | Cycle to the next tab |
| ⌘1–⌘9 | Select tab n |
| Enter | Open the selected key; confirm the focused field; run console input |
| Shift+Enter | Insert a newline in console input (v0.2) |
| Up / Down | Walk console history when the console input is focused |
| Cmd/Ctrl+click | Toggle a key row in the multi-selection (v0.2) |
| Shift+click | Select a range of key rows (v0.2) |
| Cmd/Ctrl+A | Select all loaded key rows in the browser (v0.2) |
| Esc | Cascade: confirm → palette → editor sheet → create-key panel → import preview → duplicate prompt → console gate → bulk TTL dialog → tools panel → clear multi-selection → console → inspector |
| ⌘⌫ | Delete key (confirmed) |
| ⌘J | Toggle console |
| ⌘, | Settings |

## 10. Storage locations

| Kind | macOS | Linux | Windows |
| --- | --- | --- | --- |
| Profiles + settings + console history | `~/Library/Application Support/keyline/` | `${XDG_CONFIG_HOME:-~/.config}/keyline/` | `%APPDATA%\keyline\` |
| Migration backups (`*.v1.bak`) | same directory as the migrated file | same | same |
| Log | `~/Library/Logs/keyline/keyline.log` | `${XDG_STATE_HOME:-~/.local/state}/keyline/keyline.log` | `%LOCALAPPDATA%\keyline\logs\keyline.log` |
| Passwords | Keychain | libsecret | Credential Manager |

The app directory holds `profiles.json`, `settings.json`, and (from v0.2)
`console_history.json`; all are written atomically and, where they can contain secrets or
commands, at `0600`. Log is plain text at info level: connection attempts, connection
errors, command failures, migration events (file names and versions only). Secrets,
passwords and console commands are redacted. It rotates at 5 MB into one kept-aside file.
Help → Open Log reveals it in the OS file manager.

## 11. Single-instance

A lock socket (macOS/Linux) or named mutex (Windows) makes a second launch send "focus" to
the running app and exit; focus forwarding is best-effort on macOS in 0.1, with polish in a
later milestone.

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
  app's UI, act on it and capture windows for the manual passes. v0.2 adds view-level tests
  for the palette, multi-select and bulk actions, List | Folders and sorting, the type-aware
  create-key panel, console multiline and persisted history, and sidebar simplification.
- **Store tests (v0.2)**: settings v1→v2 migration (backup written and kept as the original,
  values preserved, defaults filled, newer versions refused), v1 profiles loaded unchanged
  with newer versions refused, and console-history round-trip, trimming and corruption
  fallback.
- **v0.3 tests**: unit tests for stream/group parsing helpers, replication/slowlog/memory
  INFO parsing, export document encode/validate/decode, import collision planning and TTL
  normalization, JSON capability gating and duplicate-name validation; integration tests
  on Redis 8 + Valkey 8 for stream entry/group commands, slow log, pub/sub across a
  dedicated subscriber, `MEMORY USAGE` scan and `COPY`, plus RedisJSON get/set/create on
  Redis 8 where JSON is present (skipped when absent). View-level tests cover the stream
  inspector and groups, create-key stream, Tools tabs (slow log, memory scan/cancel,
  replica chip), pub/sub buffer/clear/cleanup, JSON pill/tree/save gate, export actions,
  import preview with skip/overwrite confirm and summary, and the duplicate prompt.
- **CI** (GitHub Actions, `ci.yml`): `golangci-lint` + `go vet` + unit tests on a
  macOS/Linux/Windows matrix; integration job on Linux with Redis, Valkey, auth and TLS
  containers; smoke builds of every release target.
- **Manual v0.2 pass**: connect → browse → filter → List/Folders and scope → sort →
  multi-select → bulk TTL/delete/copy → inspect → edit every type (including JSON
  tree/pretty) → create key with a starting entry → console history/multiline/gate → ⌘P
  palette → light/dark themes, plus the empty/error states in §8 and a 0.1-data migration
  run, on this Mac through the automation socket where it helps.
- **Manual v0.3 pass**: connect → stream inspect → add/delete/trim entry → create/ack/
  setid/delete group → Tools slow log/reset → pub/sub subscribe/publish/clear → memory scan
  top keys → primary/replica chip → RedisJSON inspect/tree/edit/create → duplicate key →
  export selection → import with skip and overwrite → light/dark themes, plus the v0.3
  empty/error states in §8 and a 0.1/0.2 data regression run.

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

7. **v0.2 docs and plan** — revise `Product_Design.md` and `Tech_Design.md` for v0.2 and add
   `v0.2_Plan.md` with the PR breakdown and verification checklist. *Done when:* the docs
   describe the settled interview decisions and match this file. (Merged first.)
8. **v0.2 store and migration** — settings v2 (layout fields), backup-before-rewrite
   migration for settings/profiles, `console_history.json` persistence, versioned release
   identity. *Done when:* store tests cover migration, backups and history round-trips.
9. **v0.2 shell redesign** — refined visual system tokens, simplified sidebar (connections
   and DBs only), three-pane workspace (full-height key table and inspector), docked
   resizable console with remembered height, inspector width persistence. *Done when:* the
   shell matches §8 and both themes pass the manual layout pass.
10. **v0.2 browser, inspector and console features** — List | Folders with breadcrumb and
    scope, sortable columns with local-sort hint, multi-select with bulk bar and bulk
    TTL/delete/copy dialogs, inline inspector editing feedback, string JSON tree/pretty
    toggle, type-aware create-key panel, multiline console input with persisted history. *Done
    when:* every §5–§7 flow works and view-level tests cover it.
11. **v0.2 palette and release prep** — ⌘P command palette and menu item, README feature
    list/keyboard map/screenshot update, version `0.2.0`, measured startup/idle re-check,
    full verification pass. *Done when:* the §12 manual pass and CI are green and `main` is
    release-ready at 0.2.0.

12. **v0.3 docs and plan** — revise `Product_Design.md` and `Tech_Design.md` for v0.3 and
    add `v0.3_Plan.md` with the PR breakdown and verification checklist. *Done when:* docs
    describe the owner's Streams/Tools/Data scope and agree with each other. (Merged first.)
13. **v0.3 streams** — stream windows, add/delete/trim, group/consumer/pending inspection,
    group create/delete/ack/setid, stream inspector, create-key stream, tests. *Done when:*
    the stream flows in §6 work on Redis 8 and Valkey 8 and view tests cover each action
    and empty/error state.
14. **v0.3 tools** — Tools overlay with Slow log, Memory and the read-replica chip; menu
    and palette entries; on-demand scans; tests. *Done when:* §8/§16 tools flows work with
    no idle polling and denied/unsupported commands degrade inline.
15. **v0.3 pub/sub** — dedicated subscriber connection, channel/pattern subscribe and
    unsubscribe, capped live buffer, publish form, cleanup on close/disconnect, tests.
    *Done when:* subscribe/publish/buffer/cleanup are covered and the subscriber never
    blocks the main client.
16. **v0.3 data** — RedisJSON probe/inspector/edit/create, JSON export/import v1 with
    preview and collision policy, duplicate key via `COPY`, tests. *Done when:* the §16
    format and flows work, are validated in unit tests and covered by view tests.
17. **v0.3 release prep** — README features/keymap/screenshot, version `0.3.0` in
    `mygo.json`, sidebar and About, startup/idle re-measurement, full verification pass.
    *Done when:* the §12 manual pass and CI are green and `main` is release-ready at 0.3.0.

Sentinel, Cluster, SSH tunnels and the rest of the post-v0.3 list start after v0.3 ships.

## 14. Packaging and identity

- `mygo.json` owns the identity: name **Keyline**, identifier `cn.barats.keyline`, version
  `0.3.0`, output in `build/`,
  Linux command `keyline` with native-UI packaging (no webview), macOS 12.0 floor, Windows
  display name. The binary is `keyline`.
- `go tool mygo build` produces the platform artifacts; the MyGo CLI rides in go.mod as a Go
  tool, so no separate install is needed. `release.yml` fires on `v*` tags, checks the tag
  against `mygo.json`'s version, and uploads the macOS universal dmg, the Linux amd64/arm64
  deb/rpm/tarballs + `install.sh`, and the Windows amd64/arm64 NSIS installers to a draft
  GitHub release.
- 0.1 ships ad-hoc signed on macOS and unsigned on Windows (no certificates yet). Signing,
  notarization, and MyGo's delta auto-updater arrive with a certificate.
- Repo `barats/keyline` is **private** for now; the owner flips it public (MIT, README-led)
  when ready.
- Versioning: semver; `v0.1.0`, `v0.2.0` and `v0.3.0` shipped (the Streams/Tools/Data
  release in [v0.3_Plan.md](./v0.3_Plan.md)). Tagging and publishing stay with the owner.

## 15. Risks and watch items

- **MyGo beta churn** — pinned to `v1.0.0-beta.6`; upgrades at milestone boundaries with a
  changelog review; MyGo ships `docs/ui/migration.md` if the API moves.
- **Linux rendering** — needs GTK 4.14+ and Vulkan; CPU fallback covers odd setups; the CI
  matrix and the milestone-6 Linux measurement catch breakage early.
- **Vendor benchmarks** — settled: the README carries Keyline's own measured startup and
  idle numbers (159 ms macOS median startup and 114 MB idle RSS measured for 0.3 on
  2026-12-18; 36 ms / 61 MB Linux from the 0.1 measurement).
- **Sort over huge loaded windows** — `ui.Table` sorting applies within the loaded-window cap
  only; the cursor order stays authoritative for pagination.
- **Secret-store quirks** — Linux without libsecret degrades to the 0600 file fallback with a
  visible warning (ADR 0002).
- **MyGo primitives for v0.2** — sortable table headers, modifier-click multi-selection,
  JSON tree rendering, and the modal palette depend on MyGo widgets; verify each against
  `MyGo_Research.md` and the pinned beta before building on it, and fall back to existing
  primitives (custom rows, `ui.List` selection callbacks, scroll views) rather than
  upgrading the pin unless blocked.
- **Migration data loss** — mitigated by backup-before-rewrite, store tests, and refusing
  newer schema versions instead of overwriting.
- **Console history sensitivity** — `console_history.json` may contain values typed into
  commands; keep it at 0600, out of logs, and trimmed to the configured cap.
- **Footprint regression** — the redesign must re-measure startup and idle RSS on this Mac
  before v0.2 is called release-ready; the README numbers are updated from the new
  measurement. The same measurement gates v0.3.
- **v0.3 server capabilities** — `XINFO` fields (`entries-read`, `lag`), `XTRIM` approximate
  forms, `COPY`, `MEMORY USAGE`, `CONFIG GET` permissions and RedisJSON type/command names
  differ across Redis/Valkey builds and modules. Probe and parse defensively, show what is
  available, and keep RedisJSON tests conditional on the module.
- **v0.3 pub/sub lifecycle** — the subscriber is a dedicated client tied to the panel and
  session context; close/unsubscribe on panel close, tab/DB switch, disconnect and quit,
  cap the in-memory buffer at 500, and coalesce UI delivery so a busy channel cannot stall
  frames.
- **v0.3 diagnostic load and sensitivity** — memory scans are explicit, off-thread, capped
  at 100k keys and cancelable; slow-log entries and pub/sub payloads stay in memory, are
  warned about in the panel and never enter logs or exports.
- **v0.3 export/import safety** — exports contain full values: atomic `0600` files, 64 MiB
  cap, sensitive-data warning, no logging; imports validate fully before writing, skip
  existing keys by default, confirm overwrites by count, restore TTLs relatively and
  report per-key outcomes.
- **v0.3 MyGo primitives** — tabbed Tools overlay, native Open/Save dialogs, stream entry
  and group tables and the reused JSON editor depend on the pinned beta; verify against
  `MyGo_Research.md` and prefer existing primitives over upgrading the pin unless blocked.

## 16. v0.3 streams, tools and data contracts

**Streams (`redisdb/stream.go`).** `StreamEntry{ID, Fields []HashEntry}` windows load newest
first (100), returning `HasMore` and the oldest ID as the load-older cursor. Actions:
`AddStreamEntry(key, id, fields)` (empty/`*` = auto), `DeleteStreamEntry`, `TrimStream`
(MAXLEN/MINID + approximate), `StreamGroups` (parses `XINFO GROUPS`, tolerating absent
fields), `StreamConsumers` (`XINFO CONSUMERS`), `StreamPending` (summary + 100-entry page),
`CreateStreamGroup(key, group, startID)`, `DeleteStreamGroup`, `AckStreamPending(key,
group, ids...)` and `SetStreamGroupID`. All derive from the session context and return
`DescribeError` text. The UI (`ui/streams.go`) owns stream/group/pending signals and clears
them on key switch/close; the editor lives in the inspector below the meta line.

**Tools (`redisdb/tools.go`, `ui/tools.go`).** `ReplicationInfo{Role, Replicas, Primary,
LinkUp}` parsed from `INFO replication`; fetched on connect and refresh, cached per
session, exposed to the header chip. `SlowLog(limit)` returns parsed entries plus `LEN`;
`SlowLogReset` clears after confirm; optional threshold read degrades to absent.
`MemoryInfo` parses `INFO memory`; `ScanMemory(ctx, db, cap, progress)` scans the current DB,
pipelines `MEMORY USAGE` and type size commands in chunks of 100, caps at 100,000 keys,
reports progress and supports cancel, returning top keys by memory and collections by
element count. `Subscribe(ctx, channels, patterns, onMessage)` builds a dedicated
`redis.NewClient` from the same `Options`/password, subscribes (`SUBSCRIBE`/`PSUBSCRIBE`),
delivers messages through a buffered channel/callback that the UI coalesces and caps at
500, and closes/unsubscribes when its context is canceled. `Publish` uses the main client.
No tool invokes a timer, ticker or poll at idle; every refresh is user/connect driven.

**Data (`redisdb/data.go`, `ui/data.go`).** `HasJSON(ctx)` probes `COMMAND INFO JSON.GET`,
falling back to `MODULE LIST` names `ReJSON`/`json`, cached on the session until reconnect.
`LoadJSON(ctx, key)` → `JSON.GET key`; `SaveJSON(ctx, key, value)` validates JSON then
`JSON.SET key $ value`. `DuplicateKey(ctx, from, to)` checks `EXISTS` then `COPY from to`.
Export/import uses the `keyline-export` v1 document:

```json
{
  "format": "keyline-export",
  "version": 1,
  "keys": [
    { "key": "greeting", "type": "string", "ttl_ms": -1, "value": "hello" },
    { "key": "user:42", "type": "hash", "ttl_ms": 60000,
      "value": [{ "field": "name", "value": "Ada" }] },
    { "key": "queue", "type": "list", "value": ["a", "b"] },
    { "key": "tags", "type": "set", "value": ["a", "b"] },
    { "key": "scores", "type": "zset",
      "value": [{ "member": "a", "score": 1.5 }] },
    { "key": "events", "type": "stream",
      "value": [{ "id": "1-0", "fields": [{ "field": "kind", "value": "x" }] }] },
    { "key": "doc", "type": "json", "value": { "a": 1 } }
  ]
}
```

`ttl_ms` is remaining milliseconds (`-1` or omitted = no expiry); export captures remaining
TTL at read time, import applies it relatively with `PEXPIRE`. Deterministic export: keys
sorted by name, hash fields sorted by field, set members sorted, zset sorted by
score/member, list order and stream ID order preserved. No connection data, secrets or
consumer groups are included. Validation rejects a wrong/unknown format or version, empty
or duplicate key names, malformed value shapes and payloads over 64 MiB before any write.
Import skips existing keys by default; overwrite is explicit + count-confirmed, checks
existence per key and writes supported types with type-appropriate commands (`SET`, `HSET`,
`RPUSH`, `SADD`, `ZADD`, `XADD` with explicit IDs, `JSON.SET` when the module is present),
then applies TTL. Results report imported/skipped/failed per key with reasons.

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
arrive post-0.2; large-value guard 1 MB / 10,000 elements.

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

## Appendix B — Settled decisions (interview of 2026-12-18, v0.2)

**Target and balance**: release-quality v0.2 that can be made public and used by outside
developers; one coherent pass led by the UX redesign with bounded daily-loop features;
stop at release-ready `main` (0.2.0, docs/README updated, CI green) and leave tagging and
publishing to the owner.

**Invariants**: native MyGo UI with no webview, keyboard-first flow, Redis-only scope, small
footprint targets, destructive-action confirms, OS secret store, English-only UI. Stay on
MyGo `v1.0.0-beta.6` unless the redesign is blocked by a missing primitive.

**Redesign scope**: keep the key-mark brand and red accent; rework information architecture,
interaction model and visual system (clearer type scale, deliberate neutral palette,
consistent radii/elevation, distinct hover/selected/focus states, one fixed density, no
density toggle).

**Layout**: three panes — sidebar limited to connections and databases (flat connection
list with status dot, inline last error, hover edit; active connection expands to DBs with
counts; footer Settings/version; collapsible, 240–360), full-height key table, full-height
resizable inspector with remembered width; console docked below the workspace. Keys and
prefix folders leave the sidebar.

**Browser**: List | Folders segmented control; List is a sortable table (Type, Key, TTL,
Size; sorting within loaded rows with a hint, reset on refresh); Folders drills into prefix
groups with breadcrumb and scope chip, filter applies inside a scope.

**Multi-select**: Cmd/Ctrl+click toggle, Shift+click range, Cmd/Ctrl+A all loaded rows, Esc
clears selection first when multi-selected; contextual bulk bar "N selected · Set TTL ·
Copy names · Delete · Clear"; bulk delete confirms with count; bulk TTL opens an input
dialog; selection clears on filter, DB change or refresh.

**Inspector**: immediate per-operation writes with pending/error feedback; string editor
keeps explicit Save with Raw / JSON / Hex and a JSON tree/pretty toggle; header with
copyable name, type badge, meta line, Rename / TTL / Delete.

**Console**: docked resizable drawer with remembered height, scrollback and clear header,
multiline input (Enter runs, Shift+Enter newline), history persisted per profile up to the
configured limit and navigated with Up/Down.

**Command palette**: ⌘P (⌘K stays filter focus); searches actions, connections, databases
and keys in the loaded scan window; never triggers its own scan; menu item added.

**Create key**: type-aware panel — name, type, optional TTL, type-specific starting entry;
confirm with a value creates atomically and opens the inspector; empty value keeps the
pending-key flow.

**Feature cut**: in — palette, multi-select + bulk actions, persisted multiline console
history, string JSON tree/pretty, folder browsing, type-aware create key. Dropped from v0.2
— duplicate key, connection folders, command favorites. Out — Sentinel, Cluster, SSH,
streams, pub/sub, slow log, import/export.

**Data**: versioned forward migration (settings v2 adds layout fields; profiles stay v1),
backup-before-rewrite, no downgrade guarantee. Console history in `console_history.json`
at 0600.

**Docs and process**: revise `Product_Design.md` and `Tech_Design.md` in place (no new ADR
for reversible UI choices); add `v0.2_Plan.md`; update README features, keyboard map and
screenshot; implement in small feature branches merged to `main` with CI green.

**Definition of done**: unit and UI tests pass, `golangci-lint`/`go vet` pass, 0.1 data
migrates cleanly, manual pass through connect → browse → filter/folders → sort →
multi-select bulk actions → inspect/edit every type → create key → console history/multiline
→ palette → light/dark themes via the automation harness, README/version at 0.2.0.

## Appendix C — Settled decisions (scope brief of 2026-12-18, v0.3)

**Target and scope**: v0.3.0 is a bounded feature pass on top of the v0.2 shell in three
pillars — **Streams** (inspector/editor and consumer groups), **Tools** (pub/sub panel,
slow log viewer, memory/big-key analysis, read-replica indicator), and **Data** (RedisJSON
module awareness, JSON import/export of selected keys, duplicate key). Connection modes
(Sentinel, Cluster, SSH) and the rest of the post-0.2 list stay out of v0.3.

**UI placement**: no new OS windows; Tools is an in-window overlay sheet over the active
workspace scoped to the connection/database, with the replica chip in the context header.
Streams live in the inspector; data actions live in the bulk bar, inspector, File menu and
palette. Esc closes the top layer including the Tools panel and data dialogs.

**Safety and limits**: explicit on-demand diagnostic actions (no idle polling); slow-log
entries, pub/sub messages and exports never enter logs; pub/sub buffer 500; slow-log
fetch up to 1,000 (default 128); memory scan cap 100,000 keys, top 100 results; stream
window 100; export/import file cap 64 MiB; import skips existing keys by default and
confirms overwrites by count; destructive stream/group/slow-log actions confirm.

**Data and compatibility**: `settings.json` stays version 2 and `profiles.json` version 1
— no migration in v0.3. RedisJSON is probed per connection and hidden when absent; import
validates fully before writing; duplicate uses `COPY` (pre-6.2 gets an explicit error).

**Process**: revise the design docs in place and add `v0.3_Plan.md`; implement in small
feature branches merged to `main` with CI green; release prep updates README, version
0.3.0, measurements and packaging. Tagging and publishing stay with the owner.
