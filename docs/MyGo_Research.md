# MyGo — Research Findings

Researched: 2026-12-08, via `curl` against https://mygo.run, the GitHub API, and
`raw.githubusercontent.com` for `github.com/egoist/mygo`. All quotations are verbatim from
the fetched sources; URLs given inline. Nothing below is reconstructed from memory.

---

## 1. Existence and maturity

| Item | Finding | Source |
|---|---|---|
| Website | https://mygo.run — reachable, live (SSR'd site) | fetched 2026-12-08 |
| Repo | https://github.com/egoist/mygo — "Develop desktop apps with native UI or web frontend in Go" | GitHub API `/repos/egoist/mygo` |
| Owner | `egoist` | GitHub API |
| Stars | **7,824** stars, 525 forks, 365 open issues (as of 2026-12-08) | GitHub API |
| Created | 2026-09-26; pushed 2026-12-08T06:10:39Z | GitHub API |
| Last commit | 2026-12-08T06:07:37Z — "fix(ui): lay out again what the layout cache kept stale (#3100)" | `/repos/egoist/mygo/commits` |
| Latest release | **v1.0.0-beta.6**, published 2026-12-08T01:12:30Z, `prerelease: false` (tagged beta but published as a release). Previous five (beta.1–beta.5) all published 2026-12-07 — i.e. six releases in two days. | `/repos/egoist/mygo/releases` |
| License | **MIT** (LICENSE: "MIT License / Copyright (c) 2026 MyGo contributors"); site footer also says "MIT License" | repo LICENSE; https://mygo.run footer |
| Maturity | Pre-1.0 beta. Blog post "Introducing MyGo 1.0 beta" (Dec 4, 2026): "MyGo 1.0 is in beta, with native UI rebuilt on views that run once and signals… and Linux on GTK 4 and Vulkan." | https://mygo.run/blog/introducing-mygo-1-0-beta |

Version-claim cross-check: the site's nav badge reads "v1.0.0-beta.6 · macOS, Linux, Windows";
the homepage links to `github.com/egoist/mygo/releases/tag/v1.0.0-beta.6`; README/getting-started
pin the CLI at `@v1.0.0-beta.6`; GitHub's latest release is v1.0.0-beta.6. **All consistent.**

## 2. Platform support

- **macOS**: web pages in WKWebView; native UI drawn with **Metal** (`ui/gpu_darwin.go` →
  `internal/gpu/metal`, taking the surface's CAMetalLayer).
- **Windows**: web pages in **WebView2** (Runtime required on Win 10, bundled in Win 11);
  native UI with **Direct3D 11** (`ui/gpu_windows.go` → `internal/gpu/d3d11`).
- **Linux**: web pages in **WebKitGTK 6.0** with GTK 4.14+ required; native UI windowing via GTK 4 and rendering with **Vulkan** via DMA-BUF (`ui/gpu_linux.go` → `internal/gpu/vulkan`; "Surfaces draw on the CPU where they show no DMA-BUF, or Vulkan has no device on a GPU").
  - *Stale-doc note:* `docs/ui/README.md` still says "with Metal on macOS, Direct3D 11 on Windows and OpenGL on Linux", while `architecture.md`, `gpu_linux.go` and the 1.0-beta blog post say Vulkan on Linux. The GPU files are authoritative; the ui/README sentence appears out of date.
- **Phones**: iOS (Metal + WKWebView) and Android (OpenGL ES + system WebView) — same Go code, same app (`docs/mobile/README.md`). Browsers: the app compiles to WebAssembly and draws with WebGL 2 (`architecture.md`, `docs/ui/browsers.md`).
- **cgo**: none on desktop. `architecture.md`: "**No cgo.** Everything builds with `CGO_ENABLED=0`… Native APIs are called at run time through [purego](https://github.com/ebitengine/purego) (`dlopen` + assembly trampolines) on macOS and Linux and through the `syscall` package on Windows, never through `import "C"`." The CLI defaults to `CGO_ENABLED=0`, so "any machine builds for every platform" (`docs/getting-started.md`, `docs/distribution.md`). **Exception: iOS/Android need cgo** to link with Xcode's/NDK's clang (`docs/mobile/README.md`, `architecture.md`). `purego v0.11.1` is in `go.mod`.
- Unsupported platforms (32-bit Windows and Linux among them): an `internal/unsupported` backend makes `App.Run` fail with a clear error while everything still compiles (`architecture.md`); `ui/gpu_other.go` returns "no GPU renderer for this platform yet".

## 3. Minimum Go version

- `go.mod`: `go 1.27.3`
- `docs/getting-started.md`: "Install [Go](https://go.dev/dl/) 1.27 or later."
- `README.md`: "With [Go](https://go.dev/dl/) 1.27.3+"

So the build constraint is **Go 1.27.3**; the docs' prose is "1.27 or later" / "1.27.3+" (minor inconsistency between the two sentences, both fetched today).

## 4. Core programming model

An app is a Go module with `main.go`. `mygo.App.WhenReady` registers startup, `mygo.App.Run` blocks in the native event loop; a window either shows a **web page** in the system webview (with typed IPC: `mygo.Bind(Greeter{})`, generated TypeScript client, `mygo.NewEvent[T]`, `mygo.Channel[T]`) or **native UI** from package `ui` (`Content: ui.View(fn)`). Both kinds can mix in one app.

Event loop / threading (`docs/architecture.md` §Threading model, verbatim excerpts):

> 1. **The main goroutine is locked to the main thread** (`runtime.LockOSThread` in `mygo.go`'s `init`), and `App.Run` must be called from it. `Run` initializes the backend and blocks in the native event loop.
> 2. **Every `platform` method is called on the main thread, and every handler callback runs there.**
> 3. **Every public method is safe from any goroutine.** … `await(ch)` … On the main thread it pumps native events with `Backend.Step` … **4. Event listeners run on the main thread** … **IPC calls run on their own goroutines**, so bound methods may block.

Native UI model (`docs/ui/README.md`):

> A view is a plain function that **runs once**, as the window opens, and makes elements… The elements last as long as the window. Nothing runs again for every frame.
> - **State is signals.** `ui.NewSignal(0)` holds a value; `Get` reads it, `Set` and `Update` change it. `ui.NewMemo` derives a value from others and keeps it until they change.
> - **Properties bind.** A property takes a value, or a signal, a memo or a function giving one… When a signal changes, only the properties that read it run again, and only what they change is laid out and painted.
> - **Structure that changes is an element too.** … `ui.Show(cond, then, otherwise)` … `ui.For(items, key, row)` … `ui.Dynamic(fn)`.
> - **Looks are style attributes** of package `style`, imported as `s`.
> - **Events are handlers.** `OnClick`, `OnKey`, `OnSubmit` and `ui.Shortcut` run between frames and change signals.
> - **The window's services** … are methods of the `*ui.Context` that `ui.Current()` returns.
> - **Tests run views without a window.** `ui.NewTester(view, w, h)` clicks, types and reads the texts.

Goroutines update state via `Context.Post` / `Window.Update` ("Everything in package ui runs on the main thread. Change signals from other goroutines through Context.Post or mygo's Window.Update." — `ui/doc.go`).

### Hello world (webview window), verbatim from `examples/hello/main.go`

```go
// Hello is the smallest MyGo app: one window and one Go method called from
// the page.
//
//	go run ./examples/hello
package main

import (
	"log"
	"runtime"

	"github.com/egoist/mygo"
)

// Greeter is callable from the page. In a real project `mygo generate`
// writes a typed TypeScript client for it; this example uses the untyped
// window.mygo.call to stay in a single file.
type Greeter struct{}

// Greet returns a greeting.
func (Greeter) Greet(name string) string {
	return "Hello " + name + ", from Go " + runtime.Version() + "!"
}

const page = `<!doctype html>
<html>
<head>
  <title>Hello MyGo</title>
  <style>
    :root { color-scheme: light dark; font-family: system-ui, sans-serif; }
    body { height: 100vh; margin: 0; display: grid; place-content: center; text-align: center; }
  </style>
</head>
<body>
  <h1>Hello MyGo</h1>
  <p id="greeting">…</p>
  <script>
    mygo.call("Greeter.Greet", "world").then((text) => {
      document.getElementById("greeting").textContent = text;
    });
  </script>
</body>
</html>`

func main() {
	mygo.Bind(Greeter{})
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Width: 480, Height: 320})
		win.Page().LoadHTML(page, "")
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
```

### Counter (native UI, signals), verbatim from `examples/counter-native/main.go`

```go
// Counter-native is a counter in native UI: a window MyGo draws itself from
// Go, with no web page. The arrow keys count too.
//
//	go run ./examples/counter-native
package main

import (
	"log"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	page   = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(16))
	big    = s.Of(s.FontSize(56), s.FontWeight(s.Bold))
	square = s.Width(44)
	muted  = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
)

func inc(n int) int { return n + 1 }
func dec(n int) int { return n - 1 }

// counter is the window's view: it runs once, and the count's text is the
// only element that changes as n does.
func counter() {
	n := ui.NewSignal(0)
	ui.Shortcut(0, ui.KeyUp, func() { n.Update(inc) })
	ui.Shortcut(0, ui.KeyDown, func() { n.Update(dec) })
	ui.Column().Style(page).Children(func() {
		ui.Textf("%d", n).Style(big)
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button("−").Label("Decrement").Style(square).OnClick(func() { n.Update(dec) })
			ui.Button("Reset").Disabled(func() bool { return n.Get() == 0 }).OnClick(func() { n.Set(0) })
			ui.PrimaryButton("+").Label("Increment").Style(square).OnClick(func() { n.Update(inc) })
		})
		ui.Text("↑ and ↓ count too").Style(muted)
	})
}

func main() {
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:   "Counter",
			Width:   360,
			Height:  260,
			Content: ui.View(counter),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
```

## 5. Widget inventory

All from `docs/ui/README.md` (fetched verbatim today) unless noted.

- **Lists — yes, virtualized.** "[List](https://mygo.run/docs/ui/list): rows of any number and height, made only while in view." `docs/ui/list.md`: "`ui.List` shows rows of a collection of any length: it makes only the rows in view, and a couple beyond each edge, so a list of millions of rows costs as much as one of a hundred." Options: `RowHeight`, `EstimatedRowHeight`, `Overscan`, `MadeWhileShown`, selection (`Select`/`SelectMany`), `OnActivate`, `Reorder`, `DragRows`, `FollowEnd` (chat/log), section `Header`, `EndReached` paging, `ScrollTo`/`Reveal`/`Visible`. Also virtualized: `ui.Tree`, `ui.Outline` ("a tree of any size, as a list or a table"), `ui.GridView`, and the command palette's results list. The gallery example demonstrates "a list of ten thousand rows".
- **Tables with sortable columns — yes.** `ui.Table` "puts a list's virtualized rows in columns under a header… the user resizes and moves the columns by their headers, and sorts the rows by clicking them." Sorting is app-controlled: `Sortable: true` columns + a `*ui.Signal[ui.SortOrder]` passed to `.Sort(order)` (or `SortBy` for multi-column with Cmd/Shift-click). Resizing, moving, fixed/frozen columns, `CellSelect` spreadsheet blocks, header/cell context menus.
- **Text input.** Single line: `ui.TextInput` "makes a single-line text field editing a `*ui.Signal[string]`"; multiline: `ui.TextArea` "a multi-line one", with `Lines(min, max)` auto-grow, virtualized paragraphs ("a text of many thousands of paragraphs opens, scrolls and takes keys as fast as a short one"), `TextRanges` styled runs, `TrackLines` gutters, undo/IME/clipboard. Monospace code text: package `ui/editor` — "a code editor and a diff viewer for native UI, designed after Zed's: syntax highlighting, several carets and selections, soft wraps, folding, finding and replacing, completions, hovers, diagnostics and inlay hints… It lays out and paints only the lines in view, so a file of a million lines scrolls and edits as one of ten." Also rich text editor, markdown viewer, token field, combobox/autocomplete, number/decimal/date/time inputs, one-time-code input, search field, find bar.
- **Buttons.** `ui.Button` (plain) and `ui.PrimaryButton` (accent), plus Link, Toggle, Segmented, SplitButton, MenuButton, Toolbar.
- **Menus — system menu bar on macOS: yes.** `docs/menus.md`: templates of `*mygo.MenuItem`; "Menus are built from templates of `*mygo.MenuItem` and used as the menu bar, context menus, the Dock menu and the menus of tray icons." `mygo.App.SetMenu(menu)` — "On macOS the menu bar belongs to the app. Apps get a default one… until they set their own"; on Linux/Windows menu bars belong to windows (`App.SetMenu`/`Window.SetMenu`). Rich roles (edit/format/window/documents/app incl. macOS-only `RoleAppMenu`, `RoleServices`, …), accelerators, badges, icons, `KeepOpen`; on macOS-only items "are left out on other platforms, so one template serves every platform". Tray icons: `docs/menus.md#tray-icons`. In-window drawn menus (`MenuBase`) available for themed menus.
- **Dialogs/modals/confirmations.** Native: `mygo.Dialog.Open/Save/Message` (blocking; Message dialogs have `Buttons`, `DefaultButton`, `CancelButton`, `DestructiveButtons` — i.e. confirmations). In-UI: `ui.Dialog` (modal over dimmed window, signal-driven, `DialogFor`), `ui.AlertDialog` ("a question about something important, with buttons"), `ui.Popover`, `ui.Tooltip`, `ui.Toast`, command palette. Web pages can sit under native menus/dialogs ("web pages inside native UI, under the menus and dialogs it shows over them" — README).
- **Tabs / split panes.** `ui.Tabs` + `ui.TabPanels` (index signal; arrows/Home/End keys); `ui.Split`, `ui.SplitVertical`, `ui.SplitPercent` — "two panes with a divider the user drags" (also arrow keys when focused; minimum 40 DIPs each side). Sidebar, Accordion, Collapsible, Grid, router with history.
- **Scrolling.** `ui.ScrollView` and `s.Overflow(s.Scroll / ScrollX / ScrollBoth)` on any box; wheel (40 DIPs/notch, Shift = horizontal), touchpads (exact deltas), touch (fling, overscroll), keyboard (arrows/PageUp-Down/Home/End "as browsers scroll pages"); scrollbars; whole-pixel move replay (`Reused`/`Moved` scene ops) instead of repainting.
- **Icons/type glyphs.** `ui.Icon` — "shows an `*ui.SVG` as an icon: in the color of the text… Icon sets such as Lucide, Heroicons, Tabler or Material Symbols work as they are." `plugins/sfsymbols` draws Apple's SF Symbols on macOS from the running system (with `Fallback(svg)` elsewhere). `ui/glyphs.go` exists in the tree. `mygo.Shell.FileIcon`/`TypeIcon` give system file-type icons.

Not found (flagged): no dedicated data-grid export/print widgets, no built-in HTML-rendering element other than `ui.WebView`/web windows. Everything else asked for exists.

## 6. Theming

- **Light/dark/system: yes.** "By default, every window follows the system's light or dark appearance using `ui.LightTheme()` and `ui.DarkTheme()`" (`docs/ui/styling.md` §Themes and preferences). App level: `mygo.Theme.SetSource(mygo.ThemeDark) // or ThemeLight, or ThemeSystem to follow the system`; `mygo.Theme.IsDark()`; `mygo.Theme.OnUpdated` (`docs/native.md` §Dark mode). Web pages follow `prefers-color-scheme`.
- **How set:** per-window `c := ui.Current()`; `c.SetTheme(t)` locks, `c.SetTheme(nil)` resumes following the system, `c.SetThemes(light, dark)` installs a custom pair. `ui.Theme` holds `Dark`, 20 palette colors, `Radius`, `FontSize`, `Font`, `Spacing`, `FocusRingWidth`/`Offset`, scrollbar options, `TooltipDelay`. `ui.Themed(t)` themes part of a view.
- Tokens: `s.Palette` (Background, Surface, Border, Text, Accent, Danger, … 20 tokens) and adaptive `s.LightDark(light, dark)` colors resolved at paint time. The default theme "already follows the accent, the contrast and the text scale, and `Animate` reduced motion" (`docs/native.md` §Accent color and accessibility).

## 7. Keyboard handling

- **Accelerators (menus):** `Accelerator: "CmdOrCtrl+N"` strings; modifier table (`CmdOrCtrl`, `Cmd`/`Super`/`Win`, `Ctrl`, `Alt`, `Shift`) and key list (letters, `F1`–`F24`, `Enter`, `Tab`, `Space`, arrows, keypad, media keys) — `docs/menus.md` §Accelerators.
- **Shortcut API:** `ui.Shortcut(mods, key, fn)` — "binds a window-wide shortcut for as long as the component, `Show` branch, `For` row or overlay that called it stays mounted"; `ui.Cmd` is Command on macOS and Control elsewhere; focus takes precedence; modal overlays hold outside shortcuts; `ui.ShortcutText(mods, key)` formats per-platform (`⌘K` vs `Ctrl+K`) — `docs/ui/input.md` §Shortcuts. Element-level: `OnKey`/`OnKeyUp` (bubbling, return true to consume), `OnShortcut`. `c.FocusTakesText()` is "the guard of single-key shortcuts".
- **Global shortcuts:** `mygo.GlobalShortcut.Register("CmdOrCtrl+Shift+Space", func(){…})`, with Wayland specifics (XDG desktop portal; KDE Plasma 6 / GNOME 48+; user may decline or rebind) — `docs/native.md` §Global shortcuts.
- **Type-to-filter: feasible.** Combobox — "a field choosing one of a list, which typing filters"; command palette — "searchable app commands… and a virtualized results list"; search field; list type-ahead via `RowLabel` ("enables type-ahead selection while the list has the focus"); `Shortcut recorder` widget lets users set shortcuts by pressing them.

## 8. Packaging / distribution

From `docs/distribution.md` and `docs/updates.md`:

- **macOS**: "`My App.app`, and a disk image `my-app-0.1.0-arm64.dmg`" (`darwin/universal` supported; asset catalogs and Icon Composer `.icon` compiled via `actool`). Signing: Developer ID with hardened runtime + timestamp; notarization via `notarytool` keychain profile, ticket stapled to app **and** dmg; provisioning profiles supported.
- **Windows**: `My App.exe` (icon, version info, per-monitor-DPI manifest, no console window) + NSIS installer `my-app-setup-0.1.0-amd64.exe` (per-user install into `%LOCALAPPDATA%\Programs\My App`, Start-menu shortcut, uninstaller, URL schemes/file associations, silent `/S`). Code signing "with `certificate` or `signCommand`"; every EXE/DLL in resources signed.
- **Linux**: executable + `my-app.desktop` entry + icons + `my-app.xml` MIME types; tarball with `install.sh`; **.deb and .rpm packages** (installs to `/opt/my-app`, depends `libgtk-4-1 (>= 4.14)`) and a **PKGBUILD for Arch**.
- **Code signing**: as above for macOS/Windows; helper executables and purego-loaded native libraries are signed inside-out.
- **Auto-updater: yes, signed with delta updates.** `mygo keygen` creates an ed25519-style signing pair; `mygo build` writes per-platform signed manifests, archives and **delta updates** ("As with Sparkle, apps download only what changed since their version"); publishing to GitHub Releases, HTTPS/S3 (`mygo build -upload`). In-app `mygo.Updater` plus the `plugins/updater` Sparkle-style window on every platform ("drawn in native UI, so it needs no webview"), background checks daily, Install / Remind Me Later / Skip This Version, prerelease channel support. CI: `docs/github-actions.md`.

## 9. Binary size / memory characteristics (stated)

- Homepage (https://mygo.run): "Binary ~7 MB · Memory, native UI ~44 MB · Memory, webview included ~62 MB · CPU at idle 0%".
- `docs/architecture.md` §Goals: "A hello-world app is a ~7 MB binary with a ~35 MB physical footprint on macOS (mostly AppKit/WebKit), ~62 MB with the processes WKWebView runs for its page, GPU and network… a small [native-UI window] takes 44 MB on macOS, and the counter example 65 to 67 MB on Linux, tiled to half of a 4K display at scale 2, 15 MB of it the window's buffer, without loading Mesa (122 to 155 MB with it). Nothing polls… the counter example idles at about 0.005% of a core on macOS… The one exception is opt-in: while an app observes the clipboard on macOS… a timer reads the pasteboard's change count every 250 ms."
- Benchmarks page (https://mygo.run/benchmarks; MyGo vs GPUI, nsh, zgui, Rune on one Mac): app size **9.8 MB** stripped release build (GPUI 3.7, nsh 10.3, zgui 18.2, Rune 23.3); startup 176 ms; memory at rest 34.8 MB; CPU at rest 0.02%; 100,000-row virtualized list scroll: 1.86 ms CPU/frame, 60 fps, peak 113 MB; live 600-cell dashboard 4.80 ms/frame. (Honest about being larger than GPUI's binary.)
- `docs/ui/performance.md`: retained-engine numbers — one label change among 3,000 rows: 0.11 ms (1 binding); keystroke in input: 6 µs; mounting 3,000 rows: 9.3 ms / 7.5 KB per row; reactive core ~30 ns per binding, ~110 ns + 5 allocations per row mount (Apple M5).

## 10. Known limitations, roadmap, caveats

Stated in docs/issues/blog (all fetched 2026-12-08):

- **Pre-1.0 beta; breaking migration.** 1.0 replaced the immediate-mode engine with retained views+signals; `docs/ui/migration.md` is a long migration table plus "Silent changes" traps; a `uimigrate` tool ships (beta.6 release notes). Releases are coming daily (beta.1–6 on Dec 7–8) — API churn likely.
- **GPU requirements.** Linux native UI needs Vulkan + DMA-BUF surfaces (GTK 4); CPU fallback where absent. Open issue #2981 "[Bug / GTK Vulkan / NVIDIA / 1.0]"; issue #2575 "Linux: native UI panics at startup on GTK 3.18, which lacks the GdkMonitor and GdkSeat APIs" (hence the hard GTK 4.14+ floor). Stale doc line in `docs/ui/README.md` still says "OpenGL on Linux" (see §2).
- **Platform gaps enumerated in docs:** unsupported platforms (32-bit Windows/Linux) fail at `App.Run`; macOS notifications only for packaged apps; Wayland global shortcuts need a desktop portal (KDE Plasma 6 / GNOME 48+), and the user may decline or rebind them; Linux secrets need libsecret/Secret Service (`ErrUnsupported` otherwise); Quick Look macOS-only; `KeepOpen`/menu badges/sender avatars macOS-only; clipboard-change watching needs a 250 ms timer on macOS.
- **Mobile needs cgo** (the only cgo anywhere) plus Xcode / Android SDK+NDK.
- **Roadmap signals from open issues/RFCs:** #615 "Layout performance: where mygo's flexbox loses time on arewelayoutyet's workloads" (31 comments — the top open issue); RFCs #2400/#2375 for a public/low-level video engine; #2666 gamepad navigation; #2577 terminal plugin on iOS/Android; #2423 macOS overlay window covering menu bar/Dock.
- The beta.6 release notes are entirely fixes ("A stability beta: fixes from 1.0's native UI, renderers, platforms, plugins and migration tools"), e.g. an OpenGL ES 3.0 varying-count limit that black-screened Android on Mali-G31 (#3061) — fixed in this release.
- No formal public roadmap document was found (no ROADMAP.md, no milestone list checked beyond the issues above).

## Things I could not verify

- Whether the website's homepage stats are machine-generated from `architecture.md` — they match it verbatim in substance, but no generation mechanism was checked.
- Star count is a point-in-time API snapshot (7,824 at 2026-12-08); the site itself doesn't display a star count to compare against.
- I did not execute the framework (no build/run), so runtime behavior (e.g. actual memory figures, GPU backend selection) is quoted, not measured.
- `docs/ui/browsers.md`, `docs/ui/testing.md`, `docs/ui/accessibility.md`, `docs/ui/data.md`, `docs/documents.md`, `docs/ui/web-view.md`, `docs/ui/windows.md`, `docs/ui/rendering.md` were downloaded but only skimmed/sampled, not fully read.
