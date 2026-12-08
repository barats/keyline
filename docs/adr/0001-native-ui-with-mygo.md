# Native UI with MyGo

Keyline draws its entire main window with MyGo's native `ui` package (GPU-drawn, signals,
views that run once), pinned to `v1.0.0-beta.6`. This keeps the product's core promise —
small binary, low idle memory, instant start — on a pure-Go, cgo-free stack, and reserves the
webview path (which MyGo also offers) for at most one opt-in visualization later.

**Considered Options**

- Electron-class stacks (what RedisInsight/ARDM use) — rejected: they are the exact footprint
  problem Keyline exists to solve.
- Fyne / Wails / raw GTK bindings — rejected: weaker virtualized-list story and no
  system-menu/dialog integration comparable to MyGo's `ui.List` + `mygo.MenuItem` model.
- Waiting for MyGo 1.0 final — rejected: beta.6 is actively maintained, and pinning the exact
  version in `go.mod` contains API churn; upgrades happen at milestone boundaries with a
  changelog review.

**Consequences**

- Builds need Go 1.27.3+ (MyGo's `go.mod` floor); the local 1.27.0 toolchain auto-upgrades via
  `GOTOOLCHAIN=auto`.
- Linux needs GTK 4.14+ and Vulkan (CPU fallback where DMA-BUF is absent); 32-bit platforms
  fail at `App.Run` and stay unsupported.
- All performance claims so far are MyGo's own; Keyline measures its own numbers for the README
  at the packaging milestone.
