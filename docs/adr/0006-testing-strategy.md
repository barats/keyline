# Testing strategy

Logic packages are unit-tested against miniredis (`redisdb`, `store`, scan pipeline with a
fake clock for the debounce); real-server integration tests run env-gated
(`KEYLINE_INTEGRATION=1`) against Redis 8.x and Valkey 8.x containers started with podman
locally and GitHub Actions service containers in CI; the CI matrix runs unit tests plus vet
and golangci-lint on macOS, Linux, and Windows and smoke-builds every release target. UI
verification is a manual run-through per milestone (connect → browse → inspect → edit →
console, plus empty/error states) with the developer dogfooding at milestone ends.

**Considered Options**

- An automated UI test suite for 0.1 — rejected: not worth the cost while the views are
  churning; MyGo's `ui.NewTester` stays available for targeted view smoke tests if a specific
  regression demands one.
- Docker for integration containers — rejected: the project standardized on podman for dev and
  test.

**Consequences**

- Vendor benchmarks remain unverified until Keyline measures its own startup/idle numbers for
  the README at the packaging milestone.
- Valkey coverage catches protocol drift early even though the product targets Redis.
