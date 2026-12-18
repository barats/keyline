<div align="center">
  <img src="resources/icon.png" width="120" alt="Keyline logo — a red key on a rounded tile">

  # Keyline
</div>

A native, keyboard-first Redis client. Go draws the UI on the GPU through
[MyGo](https://github.com/egoist/mygo); there is no web view and no Electron.
Keyline is built for one job — the daily Redis loop on large keyspaces —
and v0.3 adds Streams, the in-window Tools panel and JSON data workflows,
while Sentinel, Cluster and SSH tunnels remain later releases.

![Keyline inspecting a Redis stream and its consumer group](docs/screenshot.png)

## What 0.3 does

- **Connections**: saved profiles, URI import, Test Connection, direct and TLS
  (including a private CA), per-profile last error shown in the sidebar. The
  sidebar lists connections and expands the active one to its databases with
  key counts.
- **Secret storage**: passwords in the macOS Keychain, libsecret on Linux, or
  the Windows Credential Manager; profiles and settings stay in plain JSON.
- **Key browser**: SCAN-backed, virtualized table built for 100k+ keys,
  debounced filter, type pills, sizes, live TTLs, database selection and
  load-more. List mode has sortable Type / Key / TTL / Size columns (sorted
  within the loaded window); Folders mode drills into prefix groups with a
  breadcrumb. Multi-select supports bulk delete (count-confirmed), bulk TTL
  (set or clear), copy names and export selected keys.
- **Inspector**: a full-height, resizable pane with editors for string, hash,
  list, set, zset, stream and RedisJSON keys.
  - Streams show entries newest-first in windows of 100 with Load older, an
    Add entry composer (auto `*` ID or explicit ID), confirmed Delete entry and
    Trim (`XTRIM MAXLEN` / `MINID`, optional `~`). Consumer groups list
    consumers, pending and last-delivered ID plus read/lag when the server
    reports them; select a group for consumers, paginated pending entries
    (ACK selected), Create group (`0`, `$` or explicit ID), confirmed Delete
    group and confirmed Reset last-delivered ID (`XGROUP SETID`).
  - RedisJSON keys (`ReJSON-RL` / `json`) open with `JSON.GET` at the root in
    the existing Pretty / Tree view; explicit Save validates JSON and writes
    `JSON.SET key $ …` without touching TTL. The module is probed once per
    connection and JSON types/actions stay hidden when it is absent.
  - Rename, TTL, confirmed delete, Duplicate…, Export and the string
    Raw / JSON / Hex editor remain in the header.
- **Create key**: type-aware panel with optional TTL and a starting entry
  (string value, hash field/value, list item, set member, zset member/score,
  stream field/value) that creates the key atomically, or opens a pending key
  when left empty. `stream` is always available; `json` (default `{}`) appears
  only when the connected server has RedisJSON.
- **Tools panel**: one in-window overlay over the active workspace, scoped to
  the active connection and database, opened from the context-header Tools
  button, View menu or palette; Esc closes it, and switching tab/database or
  closing the profile closes it and stops its subscription or scan.
  - **Slow log**: `SLOWLOG LEN` / `SLOWLOG GET` (latest 128, Load more up to
    1,000) with Refresh and confirmed Reset; threshold/max length appear when
    `CONFIG GET slowlog-*` is permitted. Arguments may be sensitive and are
    never logged or persisted.
  - **Pub/Sub**: subscribe to channels or patterns on a dedicated connection
    opened only while subscribed; live list capped at 500 in memory with a
    dropped count, expand/copy payload, Publish form reporting delivered
    subscribers, Clear and Unsubscribe. No auto-reconnect; errors show inline;
    messages are never logged or persisted.
  - **Memory**: `INFO memory` summary on open/Refresh, plus an explicit
    on-demand current-DB scan (visible progress, Cancel, 100,000-key cap with
    partial results labeled) listing the top 100 keys by memory and the
    largest collections by element count, with Open to inspect. Unsupported
    or denied commands degrade inline.
  - **Read-replica indicator**: `INFO replication` is read on connect and on
    Refresh only, cached per session. The context header shows
    `primary · N replicas`, or `replica · host:port` with a danger state when
    the replication link is down; the chip hides when unavailable.
- **Data workflows**:
  - **JSON export/import**: versioned `keyline-export` v1 files (keys, types,
    remaining TTLs and full values for strings, hashes, lists, sets, zsets,
    streams and JSON; no connection details, secrets or consumer groups).
    Export from the bulk bar, inspector, File menu or palette reads full values
    off-thread in pages, guards large values, and writes atomically at `0600`
    with a sensitive-data warning and a 64 MiB cap. Import parses and validates
    off-thread, previews keys/types/TTLs/collisions, skips existing keys by
    default, and requires an explicit overwrite option plus a count-named
    confirmation; TTLs restore as relative remaining time and the final
    summary lists imported, skipped and failed keys with reasons.
  - **Duplicate key**: single-key inspector and palette action with a target
    prompt prefilled `<key>-copy` and an `EXISTS` collision check; `COPY`
    preserves type, encoding, value and TTL for every type including streams
    and JSON, refreshes the browser and opens the copy. Servers without
    `COPY` (pre-6.2) get a clear error.
- **Console**: docked, resizable bottom drawer with multiline input
  (Enter runs, Shift+Enter adds a newline), per-profile history persisted
  across launches, and a gate that makes `FLUSHALL`/`FLUSHDB`/`SHUTDOWN`
  require typing the command (ADR 0005).
- **Command palette**: ⌘P searches actions (including Tools tabs, Import,
  Export selected keys and Duplicate key), connections, databases and the
  keys in the loaded scan window.
- **Shell**: native menu bar and accelerators, settings applied live, single
  instance, plain-text rotating log, light and dark themes that follow the OS.
- **Upgrades**: 0.1 and 0.2 data load automatically. v0.3 adds no schema
  migration: `settings.json` stays version 2, `profiles.json` version 1 and
  `console_history.json` is unchanged.

0.3 connects directly or over TLS. Sentinel, Cluster and SSH tunnels, live
stream tailing, pub/sub auto-reconnect and RedisJSON path-level editing remain
later releases; see [docs/v0.3_Plan.md](docs/v0.3_Plan.md).

## Install

Download the artifact for your platform from
[Releases](https://github.com/barats/keyline/releases).

**macOS** — open `keyline-0.3.0.dmg`, drag Keyline to Applications. The 0.3
builds are ad-hoc signed: Gatekeeper blocks the first launch from another Mac.
Right-click the app and choose **Open**, or clear the quarantine flag:

```sh
xattr -d com.apple.quarantine /Applications/Keyline.app
```

**Linux** — Keyline needs GTK 4.14 or newer. Use the Debian or RPM package:

```sh
sudo apt install ./keyline_0.3.0_amd64.deb     # or arm64
sudo dnf install ./keyline-0.3.0-1.x86_64.rpm  # or aarch64
```

Or install the archive for the current user, without root:

```sh
sh install.sh keyline-0.3.0-linux-amd64.tar.gz
```

**Windows** — run `keyline-setup-0.3.0-amd64.exe` (or `arm64`). The 0.3
installers are unsigned, so SmartScreen warns on first run: **More info** →
**Run anyway**.

## Build from source

Keyline needs Go 1.27.4 or newer. The MyGo CLI is pinned as a Go tool in
`go.mod`, so no separate install is needed.

```sh
git clone https://github.com/barats/keyline
cd keyline

go run ./cmd/keyline                              # run the app
go tool mygo dev                                  # development app, rebuilds on save
go tool mygo build                                # artifacts in build/<os>-<arch>/
go tool mygo build -platform darwin/universal,linux/amd64,windows/amd64
```

Linux builds need GTK 4.14+ development libraries to run (the build itself
needs only Go). The app follows the OS theme; there is no runtime configuration
file to edit by hand.

Tests:

```sh
go test ./...
```

The Redis integration suite needs the local containers from
`scripts/dev-redis.sh` (or real Redis 8 and Valkey 8 servers at the default
addresses, or `KEYLINE_REDIS_ADDR` / `KEYLINE_VALKEY_ADDR`):

```sh
scripts/dev-redis.sh up
KEYLINE_INTEGRATION=1 \
KEYLINE_AUTH_ADDR=127.0.0.1:6391 KEYLINE_AUTH_PASSWORD=keyline-secret \
KEYLINE_TLS_ADDR=127.0.0.1:6390 \
go test ./internal/redisdb -run Integration -v
```

v0.3 integration tests cover streams and consumer groups, slow log, pub/sub
across the dedicated subscriber, `MEMORY USAGE` scans, `COPY` duplicate and the
export/import round trip; RedisJSON cases run when the module is present and
skip or report the per-key failure when it is absent.

## Keyboard

| Binding | Action |
| --- | --- |
| ⌘N / Ctrl+N | New connection |
| ⌘K / Ctrl+K | Focus the key filter |
| ⌘P / Ctrl+P | Open the command palette |
| ⌘R / Ctrl+R | Refresh the scan window and replica chip |
| Enter | Open the selected key; confirm the focused field; run console input |
| Shift+Enter | Insert a newline in the console input |
| Up / Down | Walk console history when the console input is focused |
| Cmd/Ctrl+click | Toggle a key row in the multi-selection |
| Shift+click | Select a range of key rows |
| Cmd/Ctrl+A | Select all loaded key rows |
| Esc | Close the top layer: confirmation dialog, palette, Tools panel, duplicate prompt, import sheet, editor, create-key panel, console gate, bulk TTL dialog, multi-selection, console, or inspector |
| ⌘⌫ / Ctrl+Backspace | Delete the open key (confirmed) |
| ⌘J / Ctrl+J | Toggle the console |
| ⌘, / Ctrl+, | Settings |
| ⌘W / Ctrl+W | Close the tab and its connection |
| Ctrl+Tab | Cycle to the next tab |
| ⌘1–⌘9 / Ctrl+1–9 | Select tab n |

## Performance

Measured on 2026-12-18 on this Mac (Mac17,4, Apple M5, 32 GB, macOS 27.2.1);
the Linux column is the 2026-12-15 0.1 measurement and was not re-run for 0.3.

| | macOS (0.3) | Linux (0.1) |
| --- | --- | --- |
| Startup to first frame | **159 ms** median (154–204 ms, 5 launches) | 36 ms median (0.1) |
| Idle memory, RSS | **114 MB** at rest (after 66 s) | 61 MB after 60 s (0.1) |
| Idle CPU | 0.0% | 4 ticks / 60 s (≈0.0%) |
| Artifacts (v0.3) | `Keyline.app` 39.4 MB, dmg 11.4 MB | 18.3–19.9 MB binary, 7.1–7.8 MB deb/rpm |

How the numbers were taken: startup is the app's own
`startup: first frame after N ms` log line, from process start to the first
native frame; idle is `ps` RSS on an existing profile with no connection open.
The v0.3 packaging artifacts were built on macOS (universal dmg, Linux
amd64/arm64 deb/rpm/tarballs, Windows amd64/arm64 installers) and the macOS
app bundle was launch-checked.

## Why another Redis client

RedisInsight and Another Redis Desktop Manager already cover Redis well.
Keyline's difference is the implementation: a native GPU-drawn UI instead of a
web front end, a small Linux binary, a SCAN pipeline designed for 100k+ keys,
and a keyboard-first flow. It is Redis-only on purpose, so the interface stays
about the loop developers actually run: connect, find a key, read it, edit it,
run one command, and check streams or server state without leaving the window.

## Design documents

- [Product_Design.md](docs/Product_Design.md) — what Keyline is and is not.
- [Tech_Design.md](docs/Tech_Design.md) — architecture, storage, testing, milestones,
  and the v0.3 stream/tools/data contracts.
- [v0.2_Plan.md](docs/v0.2_Plan.md) — the shipped 0.2 scope, milestones and verification checklist.
- [v0.3_Plan.md](docs/v0.3_Plan.md) — the 0.3 scope (streams, tools, data),
  milestones and verification checklist.
- [docs/adr](docs/adr/) — the six decisions behind the stack, secrets, sessions,
  the scan pipeline, safety gates and testing.

## License

MIT. See [LICENSE](LICENSE).
