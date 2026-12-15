# Registry Scale-01 implementation evidence (OPEN)

Design baseline fba79a4, same PR #20. This is an implementation checkpoint, not a completed replacement or acceptance claim.

## Foundation checkpoint

- Pinned `modernc.org/sqlite v1.64.0`, Go 1.26; pure Go build. Direct SQLite wrapper BSD-3-Clause, SQLite public domain; module ships `LICENSE`, `LICENSE-SQLITE`, `LICENSE-SQLITE_VEC`, and `LICENSE-3RD-PARTY.md`. New runtime dependencies inspected in downloaded, go.sum-pinned source: modernc/libc, mathutil, memory (BSD-style plus bundled third-party notices), google/uuid and bigfft (BSD-style), go-humanize, go-isatty and go-strftime (MIT). Include all applicable notices in release packaging; no release produced here.
- Indexed Registry tables, bounded writer transaction and durable occupancy counter, exact claim conversion, shared physical identity namespace, staged catalogue generation and observation marker operations. No full Registry payload stored in SQLite.
- Explicit empty v2 initialization, protected DB/sidecar identity checks, exact per-member claims and root/slot creation primitives. Original operational entry points and v1 fixtures have **not yet been switched**. Next: complete actual command-path integration, catalogue durable spool and coordinator, replace old fixture provisioning and full regression, then code review.
- Small native SQLite tests: quota reservation/convert/reopen, duplicate admission rollback, wrong anchor/schema, interrupted staged observation and regression all PASS. Linux amd64/arm64 CGO-disabled test compilation confirmed for the foundation; current Linux workspace short tests are to be executed in Foundation CI on real ext4. Mac's general `go test ./...` cannot execute Linux-only CLI/SSH packages; do not treat this as failure of the target Linux implementation or as Linux test evidence.
- No formal 120k physical workspace or 200k metadata scale test, no remote catalogue scaling or E5/longitudinal run, no actual customer data.

## Exit gate

Remain OPEN until all actual Registry paths use v2, durable quota/watermark recovery and negative cases are verified, fixture/SSH/PG regressions pass, and independent code review is available. Formal scale acceptance follows review, not before.

## Command-path integration checkpoint

- Foundation run 49567054886 at 96977a9 passed on the existing Linux/ext4/PG/SSH runner (longitudinal skipped as planned). This verifies the foundation and previous command paths, not the subsequent v2 switch.
- New actual checkout/init/update/status/freeze/commit/history-scope lookup and clone/update/status collection paths now use Registry v2, not v1 JSON. The trusted configured client UID explicitly invokes `dot admin registry init` against an empty isolated registry, work and stage directory; `dot admin registry verify` runs local database integrity checks. Existing nonempty registry is never migrated, removed or silently reinitialized.
- Collection attempts use durable pre-receipt markers, immutable bounded source/seal, canonical source and pins digests, batched SQL generations, independent prior-plan/latest-watermark checks and one publication transaction with all missing claims. Known regressive observations are refused without forgetting the previous verified watermark; ambiguous incomplete receipts remain blocked. Root and slot publishing reuse no-replace and filesystem sync barriers, with scoped locks and exact reservation conversion.
- Existing unit/SSH test fixtures have been updated to use the explicit v2 setup. Small synthetic quota/observation cases and Linux test compilation passed locally; actual new runtime path Foundation verification is pending. The former v1 capacity fixture is retained as historical comparison, not a deployed compatibility path.
- OPEN: complete real short regression, inspect remaining fault boundaries and resource/cleanup behavior, and document selected-schema/driver evidence before independent code review. No formal scale or longitudinal tests started.
