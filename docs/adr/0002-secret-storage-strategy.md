# Secret storage strategy

Connection passwords live in the OS secret store when one is reachable through a pure-Go
route — macOS Keychain via the `security` CLI, Linux via libsecret/Secret Service over D-Bus,
Windows Credential Manager via syscalls — because Keyline's no-cgo constraint rules out the
common cgo keyring wrappers. Where no store exists, the password is written into
`profiles.json` with `0600` permissions and the sidebar shows a persistent warning; a settings
toggle ("forbid plaintext secrets") refuses to save plaintext at all.

**Considered Options**

- `zalando/go-keyring` or similar cgo-backed libraries — rejected: they break the
  `CGO_ENABLED=0` cross-compile story that ADR 0001 depends on.
- Never persisting passwords (prompt on every connect) — rejected: it breaks the ten-times-a-day
  loop the product is built around.

**Consequences**

- Profiles store a `secret_ref` (service `keyline`, account = profile id) instead of a password;
  the fallback path is a visible, user-controlled degradation, not a silent one.
- Secrets are never written to the support log.
