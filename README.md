<div align="center">
  <img src="resources/icon.png" width="120" alt="Keyline logo — a red key on a rounded tile">

  # Keyline
</div>

A native, keyboard-first Redis client. Go draws the UI on the GPU through
[MyGo](https://github.com/egoist/mygo); there is no web view and no Electron.
Keyline is built for one job — the daily Redis loop on large keyspaces —
and leaves Sentinel, Cluster, SSH tunnels and streams to later releases.

![Keyline browsing keys, with the console open](docs/screenshot.png)

## What 0.2 does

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
  (set or clear) and copy names.
- **Inspector**: a full-height, resizable pane with editors for string, hash,
  list, set and zset keys; immediate per-operation writes with saving and error
  feedback; string values in Raw / JSON / Hex with a collapsible JSON tree;
  rename, TTL and confirmed delete.
- **Create key**: type-aware panel with optional TTL and a starting entry
  (string value, hash field/value, list item, set member or zset member/score)
  that creates the key atomically, or opens a pending key when left empty.
- **Console**: docked, resizable bottom drawer with multiline input
  (Enter runs, Shift+Enter adds a newline), per-profile history persisted
  across launches, and a gate that makes `FLUSHALL`/`FLUSHDB`/`SHUTDOWN`
  require typing the command (ADR 0005).
- **Command palette**: ⌘P searches actions, connections, databases and the
  keys in the loaded scan window.
- **Shell**: native menu bar and accelerators, settings applied live, single
  instance, plain-text rotating log, light and dark themes that follow the OS.
- **Upgrades**: 0.1 profiles and settings load automatically; the settings
  file is backed up before migrating to the 0.2 schema.

0.2 connects directly or over TLS. Sentinel, Cluster, SSH tunnels, streams,
pub/sub, slow log and import/export are on the list after 0.2.

## Install

Download the artifact for your platform from
[Releases](https://github.com/barats/keyline/releases).

**macOS** — open `keyline-0.2.0.dmg`, drag Keyline to Applications. The 0.2
builds are ad-hoc signed: Gatekeeper blocks the first launch from another Mac.
Right-click the app and choose **Open**, or clear the quarantine flag:

```sh
xattr -d com.apple.quarantine /Applications/Keyline.app
```

**Linux** — Keyline needs GTK 4.14 or newer. Use the Debian or RPM package:

```sh
sudo apt install ./keyline_0.2.0_amd64.deb     # or arm64
sudo dnf install ./keyline-0.2.0-1.x86_64.rpm  # or aarch64
```

Or install the archive for the current user, without root:

```sh
sh install.sh keyline-0.2.0-linux-amd64.tar.gz
```

**Windows** — run `keyline-setup-0.2.0-amd64.exe` (or `arm64`). The 0.2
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
`scripts/dev-redis.sh`:

```sh
scripts/dev-redis.sh up
KEYLINE_INTEGRATION=1 \
KEYLINE_AUTH_ADDR=127.0.0.1:6391 KEYLINE_AUTH_PASSWORD=keyline-secret \
KEYLINE_TLS_ADDR=127.0.0.1:6390 \
go test ./internal/redisdb -run Integration -v
```

## Keyboard

| Binding | Action |
| --- | --- |
| ⌘N / Ctrl+N | New connection |
| ⌘K / Ctrl+K | Focus the key filter |
| ⌘P / Ctrl+P | Open the command palette |
| ⌘R / Ctrl+R | Refresh the scan window |
| Enter | Open the selected key; confirm the focused field; run console input |
| Shift+Enter | Insert a newline in the console input |
| Up / Down | Walk console history when the console input is focused |
| Cmd/Ctrl+click | Toggle a key row in the multi-selection |
| Shift+click | Select a range of key rows |
| Cmd/Ctrl+A | Select all loaded key rows |
| Esc | Close the top layer: confirmation dialog, palette, sheet, create-key panel, console gate, bulk TTL dialog, multi-selection, console, or inspector |
| ⌘⌫ / Ctrl+Backspace | Delete the open key (confirmed) |
| ⌘J / Ctrl+J | Toggle the console |
| ⌘, / Ctrl+, | Settings |
| ⌘W / Ctrl+W | Close the tab and its connection |
| Ctrl+Tab | Cycle to the next tab |
| ⌘1–⌘9 / Ctrl+1–9 | Select tab n |

## Performance

Measured on 2026-12-18 on this Mac (Mac17,4, Apple M5, 32 GB, macOS 27.2.1);
the Linux column is the 2026-12-15 0.1 measurement and was not re-run for 0.2.

| | macOS (0.2) | Linux (0.1) |
| --- | --- | --- |
| Startup to first frame | **174 ms** median (163–181 ms, 5 launches) | 36 ms median (0.1) |
| Idle memory, RSS | **125 MB** at rest (after 66 s) | 61 MB after 60 s (0.1) |
| Idle CPU | 0.0% | 4 ticks / 60 s (≈0.0%) |
| Artifacts (v0.2) | `Keyline.app` 37.5 MB, dmg 11.0 MB | 17.4–18.9 MB binary, 6.8–7.5 MB deb/rpm |

How the numbers were taken: startup is the app's own
`startup: first frame after N ms` log line, from process start to the first
native frame (the first launch in the 0.2 run took 302 ms; the five-launch
median above is the steady-state figure); idle is `ps` RSS on the existing
profile with no connection open. The 0.2 Linux startup/idle column was not
re-measured in this pass; the v0.2 packaging artifacts were built on macOS
(universal dmg, Linux amd64/arm64 deb/rpm/tarballs, Windows amd64/arm64
installers) and the macOS app bundle was launch-checked.

## Why another Redis client

RedisInsight and Another Redis Desktop Manager already cover Redis well.
Keyline's difference is the implementation: a native GPU-drawn UI instead of a
web front end, a small Linux binary, a SCAN pipeline designed for 100k+ keys,
and a keyboard-first flow. It is Redis-only on purpose, so the interface stays
about the loop developers actually run: connect, find a key, read it, edit it,
run one command.

## Design documents

- [Product_Design.md](docs/Product_Design.md) — what Keyline is and is not.
- [Tech_Design.md](docs/Tech_Design.md) — architecture, storage, testing, milestones.
- [v0.2_Plan.md](docs/v0.2_Plan.md) — the 0.2 scope, milestones and verification checklist.
- [docs/adr](docs/adr/) — the six decisions behind the stack, secrets, sessions,
  the scan pipeline, safety gates and testing.

## License

MIT. See [LICENSE](LICENSE).
