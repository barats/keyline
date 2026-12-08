# Safety gates for destructive actions

Destructive actions are gated by default: key deletion uses `UNLINK` behind a confirmation
dialog; the console runs dangerous commands (`FLUSHDB`, `FLUSHALL`, `SHUTDOWN`, `DEBUG`,
`CONFIG SET`) through a typed-confirmation gate that is on by default, with a settings toggle
to block them entirely (off by default); TLS `insecure_skip_verify` is off by default and
labeled as an advanced toggle. Flush-class confirms can never be disabled.

**Considered Options**

- `DEL` as the default delete command — rejected: it blocks the server on large keys;
  `UNLINK` is semantically identical for small keys and non-blocking for large ones.
- Full blocking of dangerous console commands by default — rejected: it hampers the daily
  operator loop; the interview resolved Product_Design.md's ambiguity as "confirm gate on,
  full block opt-in."

**Consequences**

- Confirms use native `mygo.Dialog.Message` destructive buttons; flush-class commands require
  typing the command name to confirm.
- Secrets never appear in the log file; the app makes no network requests beyond the
  connections the user configures.
