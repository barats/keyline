<div align="center">
  <img src="resources/icon.png" width="120" alt="Keyline logo — a red key on a rounded tile">

  # Keyline
</div>

A native, keyboard-first Redis client. Go draws the UI on the GPU through
[MyGo](https://github.com/egoist/mygo); there is no web view and no Electron.
Keyline is built for one job — the daily Redis loop on large keyspaces —
and leaves Sentinel, Cluster, SSH tunnels and streams to later releases.

![Keyline browsing keys, with the console open](docs/screenshot.png)

## What 0.1 does

- **Connections**: saved profiles, URI import, Test Connection, direct and TLS
  (including a private CA), per-profile last error shown in the sidebar.
- **Secret storage**: passwords in the macOS Keychain, libsecret on Linux, or
  the Windows Credential Manager; profiles and settings stay in plain JSON.
- **Key browser**: SCAN-backed, virtualized list built for 100k+ keys, debounced
  filter, type pills, sizes, live TTLs, database selection and load-more.
- **Inspector**: editors for string, hash, list, set and zset keys; rename, TTL,
  and delete behind confirmation.
- **Console**: Redis command input with in-session history, tokenized arguments,
  and a gate that makes `FLUSHALL`/`FLUSHDB`/`SHUTDOWN` require typing the
  command (ADR 0005).
- **Shell**: native menu bar and accelerators, settings applied live, single
  instance, plain-text rotating log, light and dark themes that follow the OS.

0.1 connects directly or over TLS. Sentinel, Cluster, SSH tunnels, pub/sub and
stream editors are on the 1.1 list.

## Install

Download the artifact for your platform from
[Releases](https://github.com/barats/keyline/releases).

**macOS** — open `keyline-0.1.0.dmg`, drag Keyline to Applications. The 0.1
builds are ad-hoc signed: Gatekeeper blocks the first launch from another Mac.
Right-click the app and choose **Open**, or clear the quarantine flag:

```sh
xattr -d com.apple.quarantine /Applications/Keyline.app
```

**Linux** — Keyline needs GTK 4.14 or newer. Use the Debian or RPM package:

```sh
sudo apt install ./keyline_0.1.0_amd64.deb     # or arm64
sudo dnf install ./keyline-0.1.0-1.x86_64.rpm  # or aarch64
```

Or install the archive for the current user, without root:

```sh
sh install.sh keyline-0.1.0-linux-amd64.tar.gz
```

**Windows** — run `keyline-setup-0.1.0-amd64.exe` (or `arm64`). The 0.1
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
| ⌘R / Ctrl+R | Restart the SCAN window |
| Enter | Open the selected key |
| Esc | Close the top layer: confirmation dialog, sheet, console, or inspector |
| ⌘⌫ / Ctrl+Backspace | Delete the open key (confirmed) |
| ⌘J / Ctrl+J | Toggle the console |
| ⌘, / Ctrl+, | Settings |
| ⌘W / Ctrl+W | Close the tab and its connection |
| Ctrl+Tab | Cycle to the next tab |
| ⌘1–⌘9 / Ctrl+1–9 | Select tab n |

## Performance

Measured on 2026-12-15, not quoted from the UI framework:

| | macOS | Linux |
| --- | --- | --- |
| Machine | Mac17,4, Apple M5, 32 GB, macOS 27.2.1 | Ubuntu 24.04 arm64 container on the same Mac |
| Startup to first frame | **164 ms** median (155–182 ms, 5 launches) | **36 ms** median (35–64 ms, 5 launches) |
| Idle memory, RSS | **105–119 MB** at rest (60–120 s) | **61 MB** after 60 s |
| Idle CPU | 0.0% | 4 ticks / 60 s (≈0.0%) |
| Binary / installer | 36.7 MB universal `.app`, 10.9 MB dmg | 17–19 MB binary, 7.4 MB deb |

How the numbers were taken: startup is the app's own
`startup: first frame after N ms` log line, from process start to the first
native frame; idle is `ps` RSS after 60 seconds on an empty profile with no
connection open. The Linux run used Xvfb and Mesa's software Vulkan (lavapipe)
inside a container — a desktop with a real GPU can draw faster, but the binary,
packages and idle footprint are the shipped ones.

## Why another Redis client

RedisInsight and Another Redis Desktop Manager already cover Redis well.
Keyline's difference is the implementation: a native GPU-drawn UI instead of a
web front end, a 17–19 MB Linux binary, a SCAN pipeline designed for 100k+ keys,
and a keyboard-first flow. It is Redis-only on purpose, so the interface stays
about the loop developers actually run: connect, find a key, read it, edit it,
run one command.

## Design documents

- [Product_Design.md](docs/Product_Design.md) — what Keyline is and is not.
- [Tech_Design.md](docs/Tech_Design.md) — architecture, storage, testing, milestones.
- [docs/adr](docs/adr/) — the six decisions behind the stack, secrets, sessions,
  the scan pipeline, safety gates and testing.

## License

MIT. See [LICENSE](LICENSE).
