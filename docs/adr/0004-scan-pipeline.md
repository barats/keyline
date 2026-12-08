# Scan pipeline for the key browser

The key browser is fed by a cursor-based `SCAN` pipeline — filter changes debounce 300 ms and
cancel the previous scan; batches append to a signal that a virtualized `ui.List` renders;
TYPE and TTL are prefetched only for the visible range plus one viewport, pipelined in chunks
of 100; the loaded window is capped (default 200,000 rows, tunable) with the cursor preserved
so "load more" continues from the cursor. This is the feature the product pitch rests on: a
100k+ keyspace must scroll without freezing.

**Considered Options**

- `KEYS` dump — rejected outright: it blocks the server and materializes the whole keyspace,
  violating the product's first principle ("scan, don't dump").
- One TYPE/TTL round trip per visible row — rejected: N round trips per viewport stutter;
  chunked pipelines keep it to a handful per frame.

**Consequences**

- Rows show placeholder glyphs until their type/TTL fill in; TTL is authoritative only when
  present.
- Memory is bounded by the loaded-window cap, not the keyspace size; at the cap a banner asks
  the user to refine the filter.
