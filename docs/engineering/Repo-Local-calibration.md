# Repo-Local 1k / 10k calibration — PASS (2026-12-16)

Owner independently approved implementation review and explicitly authorized **1,000 and 10,000 Strand calibration only** at 11:36 BJT. This is a calibration of initial whole-Repository Clone and representative independent Strand operations, not 120k/200k capacity acceptance, longitudinal acceptance, E5, merge or deployment. No full-Repository Update is part of the active architecture.

## Exact execution and scope

- PR #21 candidate head `a2fd05436384b44c1769594f2865d33bb815d217`; actual tested merge commit `d866f82eb57df8ee6d4f3fb4accca66cfa5ccfae`, tree `7d3bb346ed84bdb44265d159e5cbc103f556a905`. [Calibration run 49712785796](https://github.com/yintaitech/dot/actions/runs/49712785796), job 153137100319, SUCCESS. Both individual `REPO_LOCAL_CALIBRATION_COMPLETE` records and `REPO_LOCAL_CALIBRATION_ALL complete` are present.
- [Regular Foundation 49712773653](https://github.com/yintaitech/dot/actions/runs/49712773653), job 153137164180, SUCCESS at the same candidate head; Longitudinal explicitly SKIPPED.
- Explicitly gated `Dot Repo-Local Calibration` workflow; same-repository PR label event only. Actual GitHub-hosted Ubuntu 24.04 x64; 4 CPUs and 8 GiB **container limits** for the disposable PG/SSH fixture and build. No real business data, host ports, production credentials or external network in the measured fixture. Two consecutive independent containers, the same pinned Go/PostgreSQL images and freshly generated SSH/TLS credentials; `docker inspect` reported 8,589,934,592 bytes and 4,000,000,000 NanoCPUs. Actual fixture image SHA256 `a0ded432b449d4f3d58dfd19e4248283c32377a537623a6a83290f545f45d534`; tagged Dot executable SHA256 `ebb4bc5b7eb92f245ee771d93cd31e19f3c4474fb1d361dfbd4eb8a46b6c2a6c`.
- Dataset generator is the same independent `tests/scale/repo_fixture.py` workload as [historical Scale-02 calibration](Repo-Scale-02-calibration.md): ordinary customers have one 128-byte file and one accepted revision; every 100th has four files and three accepted revisions. SQL fixture insertion is setup, not a measured CLI commit or checkout. Every member and both copies of every live file are checked independently by `tests/scale/repo_local_calibration.py` after actual remote Clone. All successful measured SSH operations require endpoint byte equality and exact client/authority exit records.
- Actual hosted filesystem ext4 mount: `rw,relatime,discard,journal_async_commit,nobarrier,errors=remount-ro,commit=30,data=writeback`. Earlier historical performance ran on the original isolated TEST host, also 4CPU/8GiB containers, but different physical host/disk and mount settings. **Comparison is directional, not a controlled same-host causal speedup.** File and directory fsync calls remain enabled, normal trusted recovery tests remain required; this mount/fixture does not establish physical power-cut durability. Host/container aggregate peak memory was not separately sampled; RSS below is actual process high-water mark.
- Initial attempt [49711807518](https://github.com/yintaitech/dot/actions/runs/49711807518) on `a1ba033` executed 1k Clone successfully in **15.859728 s** (18 SSH sessions; 1,801,976 transport bytes), then failed the independent oracle because it hashed the JSON payload rather than the entire encoded publication seal record. The 10k run was not reached. `a2fd054` corrected the exact-byte oracle, not production behavior or validation thresholds. This attempt is retained separately, not counted as a passing calibration or averaged with the rerun.

## Initial Clone results

| Metric | 1,000 | 10,000 |
|---|---:|---:|
| Earlier actual initial Clone (historical TEST) | 60.496 s | 607.806 s |
| Candidate initial Clone wall (actual GitHub hosted) | **15.439 s** | **150.072 s** |
| Directional historic ratio | 3.92x | 4.05x |
| First-stage objective | ≤20 s: PASS | ≤200 s: PASS |
| Further exploration objective | 10 s: not achieved | 100 s: not achieved |
| Independently verified Strand bindings | 1,000 | 10,000 |
| Independently verified files in each of live and Base copies | 1,030 | 10,300 |
| Actual SSH sessions (catalog + batch + final admission) | 18 | 159 |
| Batch sessions / SQLite member-write transactions | 16 | 157 |
| Total transport bytes (both directions, matching endpoints) | 1,801,976 | 18,001,044 |
| Client peak RSS (KiB) | 21,164 | 28,956 |
| Max individual authority peak RSS (KiB) | 16,428 | 19,836 |
| Client cumulative allocations (bytes) | 107,192,048 | 1,065,633,968 |
| Client CPU user+system | 2.887 s | 29.207 s |
| Owned allocated disk bytes after Clone | 37,609,472 | 375,078,912 |
| Owned inodes | 10,071 | 100,611 |
| Repository SQLite bytes / WAL bytes | 331,776 / 0 | 2,949,120 / 0 |
| Post-Clone independent full byte/pin verification (outside Clone) | 0.144 s | 1.427 s |

10k/1k wall ratio 9.72. No inference of capacity at 100k or 120k; no formal resource threshold, unmeasured scale, or runtime throughput guarantee is established.

### Nonoverlapping Clone stage wall time

| Tagged stage | 1k seconds | 10k seconds |
|---|---:|---:|
| Initial authorized Catalog | 0.267 | 0.454 |
| Private registry initialization | 0.006 | 0.005 |
| Batch snapshot fetch and verification | 12.271 | 120.973 |
| Batch member build wall (4 bounded workers) | 2.136 | 22.948 |
| Batch SQLite member writes | 0.026 | 0.492 |
| Full private inventory verification | 0.433 | 4.783 |
| Final private persistence | 0.033 | 0.155 |
| Final admission/publication/READY | 0.256 | 0.230 |
| Other CLI wall | 0.012 | 0.032 |

Fetch is 79.5% / 80.6% of total wall, compared to historical 1k old local member apply 48.506 seconds (80.22%). Current 10k SQLite member writes are 0.33% of total; the local architecture's fixed work is no longer the dominant stage. The historical and current hosts differ, so stage redistribution is informative, not a same-machine precise savings attribution.

Durability call observations (nested, **summed across workers**, not additive wall): 1k directory fsync 8,009 calls/1.491 cumulative seconds; file fsync 5,064/2.677. 10k directory fsync 80,009/14.907; file fsync 50,604/28.110. Successful Clone still completes the actual private inventory, SQLite checkpoint, persisted seal, final authority admission, no-replace publish and READY. No test reduces fsync requirements.

## Exact functional checks after Clone

| Single-Strand operation | 1k repository | 10k repository |
|---|---:|---:|
| Offline `admin registry verify` (all initial members) | 0.350 s | 3.393 s |
| Unchanged `update customer-000001` | 0.272 s | 0.247 s |
| Changed `update customer-000001` | 0.276 s | 0.266 s |
| `checkout` one newly created remote Strand | 0.521 s | 0.500 s |
| Add nonempty independent directory | 0.503 s | 0.489 s |
| Commit the added Strand, exact authority bytes confirmed | 0.545 s | 0.523 s |

These are one measured invocation each, not latency distributions; no concurrency-throughput or WAN claim. Mixed source corpus has 1% changed and 1% new members; only one changed member is updated and one new member checked out, as intended. Each oracle verifies all remaining existing members retained their original exact Revision and bytes; 1,001 / 10,001 local bindings and 1,031 / 10,301 files per copy verified after the two operations. Add/Commit is a separate extra single-Strand check, not counted as part of the full inventory oracle. All operations passed, including SQLite integrity, v4 four tables, exact instance/Repository/seal/READY binding, exact Workspace/Strand/Revision/Sequence and root anchors, independent live/Base byte SHA256 and no unfinished Add/Checkout intents or abandoned `.dot-init-*` tree. Final real authority accepted one new commit per batch. Existing regular Foundation separately covers concurrent operations, negative and recovery cases; calibration does not replace that coverage.

Fixture SHA256 (independent expected JSONL):

| Fixture | 1k | 10k |
|---|---|---|
| Seed | `378ccc3f5a33c08fcd2999b97f4419f4aad056ac23a858fa8d472076743965d3` | `dd093286a2f602089e4ea518179da99c9e5208f8e03193b3cc69b342082e6c73` |
| Mixed | `e9ea2101ee80f46c569f22111ac42317da0dbe1a79a21532e55c8b089b7c3637` | `3372103c1735a6cbc433d3468b3da95516b1590bf66b418d706f88c0fbe74bac` |

## Decision and next gate

First-stage calibration passes both objectives. Preserve the four-table Repository-local architecture, no global Registry and per-Strand normal transactions. The next performance opportunity would be the real transport/batch fetch stage, not new Registry or durability shortcuts. Further ≤10s/100s exploration is not met and is not needed to claim this first-stage result; do not optimize or alter protocol before independently reviewing any new scope. **Owner decision, 2026-12-16 12:00 BJT:** measured 10,000-Strand performance satisfies the current requirement; close the initial Clone scale/performance gate at 10k. Cancel planned 120k physical-scale acceptance and do not run the former 120k/200k joint capacity batch for this milestone. Keep existing technical bounds and safety checks; these are not a measured 120k/200k capability claim or a new 10k protocol hard cap. No further performance optimization is required for this decision. Longitudinal, E5, merge and production remain independently gated. Any new scale objective would require a distinct authorization and independently frozen protocol.
