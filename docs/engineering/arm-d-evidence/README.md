# ARM-01D joint acceptance

Baseline: merged C3 production source `a8874bd`. The preceding C3 review
candidate `89126e9` and [its real fixture run](https://github.com/yintaitech/dot/actions/runs/49813464120)
are historical evidence, not substitutes for this run.

The dedicated ARM-D branch (or explicit `DOT_ARM_D_ACCEPTANCE=1` in an
authorized disposable runner) exercises the same PostgreSQL 17/TLS/OpenSSH
artifact fixture and C1–C3 regular regressions followed by controlled,
synthetic capacity calibration. It does not run against a real customer,
managed service, local workspace, or production Authority. No package or
image is published by the draft PR. No 120k or Longitudinal is run.

* A17: 20 fresh CLI/SSH invocations each for 1k and 10k namespace inventory,
  filtered repository inventory, and authorized ordinary Repository Catalog.
  Compare every item to current independent SQL output; verify exactly one
  traced Authority session and cross-check both actual SSH plaintext pipe
  edges. Record subprocess wall time (not Docker startup), Linux process
  peak RSS, server and client bytes, PG `pg_stat_statements` calls attributed
  to the exact four restricted execution/login families and the bootstrap
  login, and nearest-rank p95. Frame-level reauthorization counts as DB
  work; distinguish it from per-row SQL.
* Large management response: hold the real SSH client under backpressure,
  revoke the exact management enrollment after verified stream begin, and
  require incomplete bytes, absent verified END, no successful SSH status,
  and recovery with a new enrollment, without claiming that previously
  admitted bytes can be recalled.
* C1: 4096 consecutive worst-escaping 1024-byte valid Principal labels, plus
  tail. Audit complete JSON and JSONL outputs, matching cursor and SQL,
  separately from the inventory samples.
* C3: real optional package, missing audit bind negative, empty /
  representative / near-limit ordinary registries with the 100-active-keys
  per-Principal rule, and near-16-MiB healthy
  audit log; record exact SHA-256 digest and sudo child counts, individual
  guard waits excluded from measured lock holds, list latency/peak RSS,
  audit scanning and backing reservation. Historic C3 fsync/termination
  proofs are rerun by the normal fixture. No cache or weakened gate. The preceding
  same-Principal near-100k read-only series is preserved as historical
  pre-cap evidence, not a newly admitted key population.
* Consumer pin: independently compile the actual DW-02 upstream B CLI at
  `4d2f2a83ee2fe8e0c226d97cf5a3393924506d17` and test consumer-facing
  inventory and catalog machine output with C Authority. As specified, B
  management status is not compatible with a C-enabled capability set.
  This is the Dot CLI compatibility check, not execution of the private
  DotWorks adapter/UI or its separate browser performance acceptance.

Only the `e4measure` build collects counters and durations. The default
executables do not produce telemetry, open a measurement endpoint, or change
runtime behavior. This acceptance compares synthetic inputs and prints
aggregate per-sample evidence as `DOT_ARM_D_*`, without credential logs.
