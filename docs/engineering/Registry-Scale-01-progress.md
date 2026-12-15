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

## Governance and review preparation

- Run 49569052080 at 3ed2387 exposed a common existing-root admission error: a shadowed Go error variable retained the pre-admission `sql.ErrNoRows` despite a committed reservation. The actual ext4 tests independently passed all five new-root SIGKILL recovery cuts, collection pinned resume/authority succession, and explicit v2 init. Fixed the existing-root error in 0e15827; its run 49569631866 is not evidence until complete.
- Production v1 registry read/write/whole-registry scan and global Creating coordination retired; original v1 tests remain test-only historical controls. No old-data migration or dual read is linked into the CLI.
- Explicit local integrity verification now checks schema, counter, generation pointers/counts, foreign keys, physical namespace and indexed registration/slot associations; no normal point lookup iterates all slots. Bounds include independent DB pages, metadata+WAL growth sizes, preflight free blocks/inodes and per-collection spool limit. An unresolved attempt may prevent that collection from progressing until a trusted disposition; unrelated admitted paths remain independent when DB/storage are safe. Read-only SQLite metadata snapshots use a deferred transaction rather than taking the writer lock.
- Additional short regressions: actual competing SQLite writer admissions, actual SQLite allocator FULL rollback preserving prior claims and marker, point/range EXPLAIN index plans, source-seal/verified/mid-import/after-publish SIGKILL, wrong DB anchor/schema, legacy/missing DB, DB hardlink and WAL symlink. Linux ext4/SSH run must establish actual evidence; native SQLite short tests pass on Mac.
- Future gated acceptance entry points: `DOT_REGISTRY_SCALE_PHYSICAL=1000|10000|120000` for real isolated root/slot/empty verified bases, exact indexed mapping and sampled base verification; `DOT_REGISTRY_SCALE_METADATA=200000` for metadata count/overflow. Both require an explicit disposable fixture and are skipped by ordinary CI. Neither was run during implementation. Calibration, absolute resource bounds and final physical evidence remain after independent review. No remote scale/longitudinal/E5 execution.

### Concrete schema mapping

The logical registration/registration_intent/membership_reservation contracts are represented by a single indexed durable `claim` per workspace path and binary workspace identifier, with RESERVED/CREATING/INITIALIZING/REGISTERED phases and exact bounded per-row payload. Thus claim conversion cannot double charge or release capacity. Collection membership identity and physical root/slot/staging identities have independent SQL uniqueness constraints, and selected catalogue generations contain indexed per-Strand rows. Source spools are protected and retired only after marker resolution and exact publication; ambiguous partial spools remain blocked. SQLite's local page/sidecar envelope and filesystem headroom are distinct from the asset data limits.

The 200k claim ceiling applies across all repositories on the client, not to each individual business Repository. The remote complete catalogue is still bounded by its original 100k rows; no whole-repository 120k remote clone capacity is asserted.

- Run 49569631866 at 0e15827 completed successfully: actual Linux/ext4 Go suite, Python Oracle, PostgreSQL 17 and real SSH regression all passed (Foundation 10m17s; longitudinal skipped). This confirms the actual v2 command path plus initial observation crash cases after fixing the existing-root admission issue. The final governance/1001-member interrupted staging/explicit scale-test entry-point commit still requires its own Foundation result.
