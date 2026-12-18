# Redis client — product design

A lightweight, native desktop Redis client written in Go with [MyGo](https://mygo.run). The app is a single small binary (about 7–10 MB) that draws its own UI on the GPU. No Electron, no bundled browser, no webview on the main path.

Working name: **Keyline**.

Status: 0.1 shipped (2026-12-16), v0.2 shipped (2026-12-18), v0.3 shipped (2026-12-18).
This revision (2026-12-18) keeps the shipped v0.2 description and records the shipped
**v0.3** scope — Streams, Tools and Data. The settled v0.2 interview decisions are recorded in [Tech_Design.md](./Tech_Design.md)
Appendix B, the v0.3 scope decisions in Appendix C, and the delivery plans in
[v0.2_Plan.md](./v0.2_Plan.md) and [v0.3_Plan.md](./v0.3_Plan.md).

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
6. **One place per job.** Connections and databases live in the sidebar, keys in the browser, the value in the inspector, commands in the console. Nothing is listed twice.
7. **Immediate, honest writes.** Field edits go to Redis as you confirm them and report errors in place; only multi-line value edits stage behind Save. Destructive actions confirm.

## Information architecture

One main window, three panes and a docked console drawer (v0.2):

```text
┌ Connections ──────┬ Key browser ─────────────────┬ Inspector ──────────┐
│ ● local dev    ✎  │ filter… [List | Folders]     │ key name        TTL │
│   DB 0   5        │ New key            ⟳         │ type badge          │
│   DB 1   0        │ ─────────────────────────────│ encoding · memory · │
│ ● staging    ⚠    │ type  key        TTL   size  │ size · TTL countdown│
│                   │ hash  user:42    1m    79 B  │ ─────────────────── │
│                   │ string greeting  59m   48 B  │ editor by type      │
│                   │ N selected · Set TTL · Copy  │                     │
├───────────────────┴──────────────────────────────┴─────────────────────┤
│ Console   redis> GET user:42                                  Clear   │
└────────────────────────────────────────────────────────────────────────┘
```

- **Connections** — a flat list of saved profiles: status dot, name, and the last error
  inline when a connection failed. The active connection expands one level to its databases
  with key counts (a single keyspace for cluster). Editing a connection is one hover action
  away; Settings and the version sit in the footer. Collapsible and resizable (240–360 px).
- **Key browser** — a full-height table with Type, Key, TTL and Size columns. A
  List | Folders control switches between the sortable flat table and prefix-group
  drill-down with a breadcrumb and scope chip; the filter applies in both. Multi-select
  opens a contextual bulk-action bar.
- **Inspector** — a full-height, resizable right pane (width remembered) for the open key:
  copyable name, type badge, meta line, actions, and the editor for the key's type.
- **Console** — a docked bottom drawer spanning the workspace, resizable with its height
  remembered, carrying scrollback, multiline input, and per-profile history. Not a full
  terminal emulator.
- **Command palette** — ⌘P over actions, connections, databases, and the keys in the loaded
  scan window.
- **Tools panel** — one in-window overlay over the active workspace with Slow log,
  Pub/Sub and Memory tabs, opened from the context header, View menu or palette. The
  context header also carries a read-replica chip (`primary · N replicas` or
  `replica · primary host:port`, danger when the link is down), refreshed on connect and
  on demand, never polled.

## Designed features

### Shipped in 0.1

- **Connections** — saved direct profiles, URI import, Test Connection, direct and TLS
  (including a private CA), per-profile last error in the sidebar, secrets in the OS secret
  store with a guarded plaintext fallback.
- **Key browser** — SCAN-backed virtualized list for 100k+ keys, debounced filter, type
  pills, sizes, live TTLs, database selection, load-more, create/rename/delete/TTL.
- **Inspector** — editors for string, hash, list, set and zset; size guard before loading
  large values; rename, TTL and confirmed delete.
- **Console** — single-line input, in-session history, tokenized arguments, reply
  formatting, dangerous-command gate.
- **Shell** — native menus and accelerators, live settings, single instance, log, About,
  OS-following light/dark themes.

### v0.2 — redesign and daily-loop depth

**Visual system and layout**

- Refined visual system within the Keyline brand (key mark, red accent, OS-following light
  and dark themes): a clearer type scale (sans for UI, monospace for keys, values and
  numbers), a deliberate neutral palette, consistent radii and elevation, and distinct
  hover, selected and focus states. One fixed density, no density toggle.
- Three-pane workspace: sidebar (connections and databases only), full-height key table,
  full-height resizable inspector. Console docks below the workspace.
- Sidebar: flat connection list with status dot, inline last error and a hover edit action;
  the active connection expands to its databases with key counts; footer keeps Settings and
  version; collapsible and resizable.

**Key browser**

- `SCAN` with match pattern and count, infinite load-more, debounced filter, database
  selection, refresh without losing the filter (as in 0.1).
- List | Folders control. List is a table with Type, Key, TTL and Size columns; clicking a
  header sorts within the loaded window (with a subtle hint that sorting is local to loaded
  keys, reset on refresh). Folders groups by first prefix segment with counts and drills in
  with a breadcrumb and scope chip; the filter applies inside a scope.
- Multi-select: Cmd/Ctrl+click toggles, Shift+click selects a range, Cmd/Ctrl+A selects all
  loaded rows, Esc clears the selection first when more than one row is selected.
  Selection clears on filter change, DB change or refresh.
- Contextual bulk bar while multi-selected: "N selected · Set TTL · Copy names · Delete ·
  Clear". Bulk delete confirms with the count; bulk TTL opens a small TTL input dialog.
- Type-aware create-key panel: name, type, optional TTL, and a type-specific starting entry
  (string value, first hash field + value, first list item, first set member, first zset
  member + score). Confirming with a value creates the key atomically and opens it;
  confirming with an empty value keeps the pending-key flow (first edit creates it).

**Inspector**

- Full-height, resizable right pane with remembered width.
- Header: copyable key name, type badge, meta line (encoding, memory usage, size, TTL
  countdown), and Rename / TTL / Delete actions.
- Immediate per-operation writes: inline table editing for hash/zset/set/list (click or
  Enter to edit a cell, add-row inline, per-row delete) commits to Redis with visible
  pending and error feedback.
- String editor keeps its explicit Save button and Raw / JSON / Hex modes; JSON mode shows
  pretty JSON with a tree/pretty toggle.
- Size guard and overwrite confirmations unchanged.

**Console**

- Docked bottom drawer spanning the workspace, toggled with ⌘J and the bottom-strip CLI
  button.
- Drag-resizable height, remembered across launches.
- Multiline input: Enter runs, Shift+Enter inserts a newline.
- History persisted per profile up to the configured limit, navigated with Up/Down.
- Scrollback and clear in the drawer header; dangerous-command gate unchanged.

**Command palette**

- Opened with ⌘P (⌘K remains the key-filter shortcut) and a menu item.
- Fuzzy search over actions (new key, toggle console, settings, refresh, switch theme, …),
  connections, databases, and keys in the currently loaded scan window. Selecting a key
  opens it; the palette never triggers its own keyspace scan.

**Shell and data**

- New menu item for the command palette; README keyboard map updated.
- Settings retain their existing surface; console height and inspector width are
  remembered automatically. No new user-facing settings for layout.
- Forward migration: 0.1 profiles and settings load automatically, with a backup taken
  before any file is rewritten. No downgrade guarantee.
- Version 0.2.0 across the app, About and packaging.

### v0.3 — Streams, Tools and Data (shipped 2026-12-18)

**Streams**

- Stream inspector replacing the placeholder: newest-first entries in windows of 100 with
  Load older, ID/timestamp/field/value display, Add entry (auto `*` or explicit ID),
  Delete entry (`XDEL`, confirmed) and Trim (`XTRIM MAXLEN` / `MINID`, confirmed). The
  meta line keeps `XLEN` and the large-value guard applies.
- Consumer groups section: `XINFO GROUPS` list, group detail with `XINFO CONSUMERS` and a
  paginated pending list (`XPENDING`, 100 per page); Create group (`0`, `$` or explicit
  ID), Delete group (confirmed), ACK pending entries (`XACK`) and reset last-delivered ID
  (`XGROUP SETID`, confirmed).
- `stream` joins the create-key types with an optional field/value starting entry; an
  empty entry keeps the pending-key flow and the first `XADD` creates the stream.
- Explicit refresh/Load older only; no live tail.

**Tools**

- In-window Tools panel with Slow log, Pub/Sub and Memory tabs, scoped to the active
  connection and database. Switching tab/DB or closing the profile closes the panel and
  stops its subscription or scan.
- **Slow log** — `SLOWLOG LEN` / `SLOWLOG GET` (latest 128, Load more up to 1,000),
  ID/time/duration/client/command table, Refresh and confirmed Reset; threshold shown
  when `CONFIG GET` is allowed; warning that arguments may hold sensitive values; never
  logged or persisted.
- **Pub/Sub** — subscribe to channels or patterns on a dedicated connection opened only
  while subscribed, live message list capped at 500 in memory with dropped count, expand/
  copy payload, Publish form reporting delivered count, Clear and Stop; no auto-reconnect
  in v0.3; connection errors inline; messages never logged or persisted.
- **Memory** — `INFO memory` summary on open/Refresh, plus an explicit on-demand current-DB
  scan (`SCAN` + `MEMORY USAGE`, visible progress, Cancel, 100k-key cap, partial results
  labeled): top 100 keys by memory and largest collections by element count, with Open to
  inspect; unsupported or denied commands degrade inline.
- **Read-replica indicator** — `INFO replication` on connect and refresh, cached per
  session: primary with replica count, or replica with primary address and link status
  (danger when down); hidden quietly when unavailable.

**Data**

- **RedisJSON awareness** — probe the module once per connect; when present, JSON keys
  (`ReJSON-RL` / `json`) show a `json` pill and open in the inspector via `JSON.GET` with
  the existing tree/pretty view; Save validates JSON and writes `JSON.SET key $ …` with
  TTL untouched; `json` joins create-key types when the module is present. Absent module:
  JSON type and actions are hidden, never shown as errors.
- **Import/export selected keys as JSON** — versioned `keyline-export` v1 file with key,
  type, remaining TTL and full value for core types, streams and JSON (no secrets,
  connection details or consumer groups); Export from bulk bar, inspector or palette via
  native Save dialog, full values read off-thread in pages, large-value guard first,
  atomic `0600` write, sensitive-data warning, 64 MiB cap. Import via native Open dialog
  with off-thread validation, preview sheet of keys/types/TTLs/collisions, skip existing
  by default, explicit overwrite option plus count confirmation, relative TTL restore,
  per-key failures reported, and a final imported/skipped/failed summary.
- **Duplicate key** — single-key inspector/palette action with target-name prompt
  (prefilled `<key>-copy`, collision-checked), using `COPY` to preserve type, encoding,
  value and TTL for every type including streams and JSON; refresh and open the copy;
  clear error when the server lacks `COPY`.
- Version 0.3.0 across the app, About and packaging; `settings.json` stays version 2 and
  `profiles.json` version 1 (no migration in v0.3).

### Post-0.3 — later

- Sentinel, Cluster and SSH tunnels that survive reconnect.
- Keyspace notifications as an opt-in live tail; embedded webview chart if native drawing
  is the wrong tool; auto-update via MyGo’s signed updater.
- Connection folders and command favorites; bulk duplicate; consumer group claiming and
  consumer management; stream live tail; RedisJSON path-level editing.
- Memory sampler history and slow-log archives; import/export of consumer groups or
  RDB/binary formats.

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

- No command from the key browser is unconfirmed when it destroys data. v0.3 adds
  confirmations for stream entry delete/trim, group delete/setid, slow-log reset,
  import overwrites and duplicate target collisions.
- Console blocklist for flush/shutdown/config, overridable in settings with a warning.
- TLS skip-verify is off by default and labeled.
- Secrets are not written into the support log. Slow-log entries, pub/sub messages and
  exports are never logged; exports are written atomically at `0600` with a visible
  sensitive-data warning.
- The app does not phone home and never polls Redis at idle; diagnostic reads happen on
  connect, open, Refresh or explicit action.

## Settings

- Theme (light / dark / system).
- Scan count (default 300).
- Large-value threshold (default 1 MB / 10,000 elements).
- Block dangerous console commands (default off; confirms default on).
- Console history length (default 500; history is now persisted per profile).
- Confirm on delete (default on; cannot disable flush confirms).
- Console drawer height and inspector pane width are remembered automatically, with no
  setting to edit by hand.
- v0.3 adds no new user-facing settings and no settings schema change: tool limits and
  caps are fixed safe defaults shown in the panels (`settings.json` stays version 2).

## Packaging

MyGo’s normal outputs:

- macOS: `.app` and disk image, signed when the maintainer has a certificate.
- Linux: binary plus desktop entry, `.deb` / `.rpm`.
- Windows: `.exe` and installer.

Idle and startup numbers should be listed in the README from a real measurement (Apple Silicon and one Linux box), not from marketing copy.

## Open-source stance

Ship it. The market already has good free tools, so the README should lead with the differentiator (native UI, small binary, Redis-only, keyboard-first large keyspaces) and a short honest comparison, not a claim of being “the best Redis GUI.”

MVP bar before a public 0.1 (met):

1. Direct + TLS connection, saved profiles.
2. SCAN browser that stays responsive.
3. Editors for string, hash, list, set, and zset.
4. Delete, TTL, rename.
5. Console with history and a dangerous-command gate.
6. Dark/light theme.

Bar before a public v0.2 (met):

1. The three-pane redesign and refined visual system are in place and hold up in both
   themes.
2. Multi-select bulk actions, List | Folders browsing, sortable columns, the type-aware
   create-key panel, persisted multiline console history and the ⌘P command palette work
   end to end.
3. 0.1 data migrates cleanly with a backup.
4. Docs and README match the shipped app, and the measured startup/idle numbers are
   re-checked.

Bar before a public v0.3:

1. Streams can be inspected, extended, trimmed, pruned and managed through consumer
   groups without the console.
2. Tools covers slow log, pub/sub, memory analysis and the replica indicator, all
   on-demand and bounded, with clean shutdown for subscriptions and scans.
3. Data covers RedisJSON keys when the module is present, JSON export/import with a safe
   preview and collision policy, and duplicate key.
4. Existing 0.1/0.2 data loads with no schema regression; docs and README match the shipped
   app; startup/idle numbers are re-measured.

Sentinel, Cluster and SSH remain planned for a later milestone after v0.3. A half-finished
cluster mode is worse than a label that says “standalone only.”

## Success criteria

- Cold start feels immediate next to RedisInsight / ARDM on the same machine.
- Idle memory stays in the tens of megabytes with one connection open and no scan running.
- Browsing a keyspace of 100k+ keys does not freeze the window.
- A developer can do the daily loop — connect, find a key, read it, edit a field, run one command — without reading docs.

## Non-goals for the design doc itself

This document does not pin MyGo widget names or file layout. Those follow the native template (`main.go` view, signals, `go-redis` behind a small client wrapper) once implementation starts.
