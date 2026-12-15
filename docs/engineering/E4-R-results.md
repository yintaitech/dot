# E4-R — bounded local checkout recovery journal

**Candidate correction implemented and targeted capacity re-test PASS; E4 remains OPEN pending independent review.** Owner authorized the scoped correction on 2026-12-15. No change to the frozen DD-03 safety model or DD-05 resource limits. No E5, production deployment, formal Must credit, or merge.

## Scope and implementation

The original capacity trial of `6fb2f6e` failed after 900.006 s at a legal 100,000-entry target (8,334 files, 91,666 directories). Each directory extended the selected JSON state and forced serialization, checksum/readback and atomic replacement of all previously recorded identities. This produces quadratic cumulative serialization/write volume in directory count. The failed run and all 85 E4 formal timing samples remain immutable.

Corrected source: `e5781b633061a83881fde40e911d6c76fafe7ca2`, tree `3880f1cf023cff22a3143b0f420abde3337c529b`; [PR #16](https://github.com/yintaitech/dot/pull/16). The only runtime change is initial checkout's protected progress representation and its storage preflight, intent recovery and selected cleanup. Update, remote protocol, authority, history, acceptance, resource limits and CLI grammar remain unchanged.

- The immutable checkout intent and pinned target remain authoritative for the operation. New transitions retain a bounded progress hash in the atomically selected state, with no growing inline directory list; the journal is bound to that intent by its digest.
- Each directory action appends a 64-byte record: its index, device/inode/mount identity and chained SHA-256. The chain is domain-separated and seeded by the exact intent digest. The selected cursor/hash is atomically advanced *only* after checking and syncing the action, writing and syncing its journal bytes, then reading back the exact record; the next action is forbidden until cursor publication is durable. File actions still advance the same selected cursor only after their original pre/post and sync checks. The protected file is regular, single-link, permission/identity checked, bounded in storage preflight to 6,400,000 bytes at the declared 100,000 entries.
- Restart under the existing exclusive workspace/registration lock verifies the selected prefix and exact live topology/identities/bytes, re-establishes durability and allows at most one unselected directory record. Any retained partial record must match the expected next record byte-for-byte for the actual verified and re-synced postcondition, or fail closed; no blind truncation, no cursor skipping. An extra tail without the postcondition, wrong identity, missing/corrupt selected prefix or unsafe path blocks and preserves evidence.
- Before READY, the entire live target and selected journal chain are checked again; READY, exact base and cleanup binding are published atomically. Cleanup validates the retained intent and progress chain and removes only the selected protected artifacts after durable publication. The old inline format remains readable and resumes its original code path (no destructive conversion; old interrupted workloads may retain the old performance cost). Previously completed READY records remain unchanged; backward use of an old binary during a new logged transition is not promised.
- Recovery record processing is linear in directory count for an uninterrupted run (one bounded record per directory and bounded state per action, linear prefix verification on reopen/finalization). Restart still intentionally revalidates the complete relevant prefix and target; no performance guarantee for arbitrary numbers of restarts. No relaxation of fsync, identity, full verified content or atomic cursor semantics.

## Actual tests

[CI 49526771081](https://github.com/yintaitech/dot/actions/runs/49526771081) on b0f69a9 and [CI 49527552735](https://github.com/yintaitech/dot/actions/runs/49527552735) on corrected source both exited 0 under `gh run watch --interval 10 --exit-status`. Final foundation passed in 3m51s: Linux/ext4 full Go tests and vet/build, independent Python/golden vectors, PG/SSH fixture including ordinary checkout/update/freeze/commit and failure recovery. The separate longitudinal job was skipped; no new 3,000 Revision claim. macOS cannot execute the Linux-only packages; cross-build and Linux CI provide actual execution evidence.

- Two existing real SIGKILL cases after actual directory/file action but before cursor; four new actual SIGKILL cases after partial log, complete but unselected log, selected cursor, and actual cursor rename before parent fsync: all recovered exact target with original directory identity.
- Seven rejection cases: missing log, truncated selected prefix, altered selected prefix, excess tail, replaced live directory, wrong partial tail, and a well-formed tail without live postcondition. All blocked without advancing selected state or installing the remaining file; retained bytes unchanged.
- Legacy-inline-format interrupted checkout resumed successfully.
- Three READY cleanup cases: after actual READY rename interrupted by injected error with journal retained, after durable removal of journal, and corrupted retained journal rejected. All passed. These are targeted process/fault tests, not physical power-loss evidence.

## Actual full capacity re-test

Same isolated TEST Linux/ext4, pinned Go 1.26.11, PG17.12, loopback SSH; 4 CPUs / 8 GiB, network-none container; original 900 s CLI overall gate and 60 s idle gate. One fresh synthetic fixture, no automatic retries. Source archive SHA-256 `28562c128ac1397f81ec821fb419499714428541ebf867bba5bfe5dbe52a4072`; built binary SHA-256 `6d9dd1a8bc7b186d2e2dc3efa88b3a3125699da007a9c961dd3d0ba68382ae2c`.

| Operation | Actual wall s | Actual result |
|---|---:|---|
| PostgreSQL exact-entry boundary | 42.900 | 100,000 accepted; 100,001 atomic reject; shrink and equivalent later growth verified |
| Full local checkout | 623.808 | OK / READY, exactly 100,000 physical entries and 8,334 empty files |
| Status | 4.727 | OK, clean |
| Diff | 4.707 | OK, clean |
| Freeze | 93.487 | OK / READY, complete raw output 2,026,592 bytes |
| No-op commit | 407.407 | exit 0, verified NOT_ACCEPTED / NO_CHANGES, unchanged base |
| Extra physical entry | 9.147 | exit 8, LIMIT_EXCEEDED, extra sentinel bytes retained and 100,001 entries actual |
| Status after removal of fixture-only extra path | 9.143 | OK, clean, exact original base |

Actual terminal marker: `E4_CAPACITY complete exact_entries=100000 assets=8334 physical_excess=REJECT`; isolated profile exit 0. All base references verified unchanged by no-op and overlimit; no OOM. Dedicated experiment container removed; preexisting newvoyage/wolong/threebody remained healthy and docker0 remained UP. [Fingerprint-bound measured evidence](e4-evidence/capacity-e4r-e5781b6.json). Full raw archive retained for independent review.

| Checkout client telemetry | 6fb2f6e failed partial run | e5781b6 full success |
|---|---:|---:|
| Wall seconds | 900.006 (RETRYABLE) | 623.808 (READY) |
| Cumulative allocated bytes | 732,204,048,000 | 2,865,888,408 |
| Allocation count | 4,984,440,661 | 43,688,151 |
| CPU user+system seconds | 816.716 | 62.011 |
| GC count | 44,180 | 367 |
| Peak RSS KiB | 80,700 | 67,696 |
| Historical codec-counted read bytes (includes replay; not transport exact) | 901,094 | 901,094 |

At different live samples, selected cursor 31,729 and 67,244 had the same 1,123-byte selected state, zero inline identities, and journal sizes 2,030,656 and 4,303,616 bytes respectively (64 bytes per directory); at cursor 98,773, all 91,666 directory records occupied 5,866,624 bytes and state remained 1,123 bytes. The journal is removed after durable READY cleanup.

Cumulative allocation fell about 99.61% and measured CPU time about 92.41%, despite the new run finishing where the old run did not. These are observations for a single failure/one success, not a statistically established speedup or performance SLA. Wall time is still substantial for an intentionally deep maximum-entry tree. Sequential per-action durability and filesystem I/O are plausible residual drivers; separate fsync time was not measured, so no exact attribution. Freeze/no-op at this shape are likewise expensive but completed, with no change to guarantees. Do not weaken the safety contract to reduce latency.

## Review disposition

Observed local declared-entry blocker is corrected on the tested candidate. Retain original timeout, original early Verify interruption, prior E4 samples and limits. Separate optional 100k × 10k high-active prefix, remaining boundary combinations (including projected update at exact entry limit), max transition/count, deployment and consumer acceptance cases are not retroactively passed. No mechanical change to 39 formal Must credits, no E3 re-run or additional optimization campaign. Request independent review of the E4-R source, journal/legacy/cleanup safety and evidence; only then decide E4 closure.

## Independent review response (2026-12-15)

Owner review of 6432f95 found P1-01 (staged directory listing overwritten before journal selection), P2-01 (codec replay overcounts transport), and P2-02 (capacity script did not enforce all exact semantic assertions). Accepted. Candidate remedies: distinct stage/generation listings plus real pre-MATERIALIZING SIGKILL recovery without remote re-fetch; tag-only counting at SSH pipe endpoints rather than generic codec; exact pin/status/diff/freeze/no-op/base/manifest and independent authoritative head/active-version assertions. Original 85 timings and initial E4-R capacity success stay historical; subsequent focused CI/transport/capacity evidence will be reported separately, no automatic closure.
