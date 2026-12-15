# E4 engineering measurement report — review candidate

Status: **E4 engineering measurement PASSED — owner re-review and both targeted trials complete; final report CI/merge gate remains.** Original timing data remain pre-fix; no timeout increase, weaker validation, formal Must credit or production scope. See [E4-R complete review response](E4-R-results.md).

## Provenance and boundaries

- [E4 engineering log](E4.md), [PR #16](https://github.com/yintaitech/dot/pull/16), main baseline `ac9bdd82c94419142c3d823d48ce00c76133bae6`. Base first run `a066a60` and continuation/high cardinality `808b735` share the same measurement/runtime source. Diagnostic, capacity and maximum history `6fb2f6e`. [Last tested foundation CI 49517439160](https://github.com/yintaitech/dot/actions/runs/49517439160) passed; long job skipped. E3 3,000 Revision accepted evidence on merged exact tree remains historical and was not repeated.
- Actual original isolated TEST Linux/ext4, PG17.12 with fsync/synchronous_commit on, real OpenSSH/TLS loopback, pinned Go1.26.11 build, explicit 4 CPU / 8 GiB container cap, no warm-cache flushing claim. Independent synthetic fixture SQL setup is not actual accepted CLI throughput. Each timed commit uses a separate equivalent logical scope, and checkout uses a fresh full root. Every successful sample checks full verified history, exact manifest/bytes and post-state; no production schema or services modified.
- **85 official successful timed samples**, 22 separately excluded warmup samples (original base 15, tail 5, cardinality 2). The original 10k reproduction setup failure remains visible: first base batch 70/90 timed operations complete (55 measured +15 warmup), one 60-second precondition Verify failure, 20 timed outcomes not executed in that batch. Fresh independent tail completed 20 remaining measured +5 separate warmups. This is conditional timing, not perfect end-to-end reliability. Full raw records linked below.

## Wall time (seconds): median [min–max], 5 measured repetitions per populated cell

| Revisions / live assets | Fresh checkout | Exact pinned file | Commit one change | Clean update one change | Commit five changes |
|---|---:|---:|---:|---:|---:|
| 100/200 | 2.490 [2.484–2.520] | 0.234 [0.234–0.270] | 3.520 [3.484–3.630] | 1.078 [1.065–1.109] | 3.574 [3.522–3.575] |
| 1000/200 | 2.697 [2.347–3.225] | 0.634 [0.304–1.150] | 3.548 [3.461–6.062] | 1.141 [1.125–2.001] | 5.620 [3.533–6.646] |
| 10000/200 | 3.016 [2.969–18.038] | 0.838 [0.824–0.878] | 5.146 [5.079–5.492] | 1.674 [1.660–1.734] | 5.139 [5.109–5.213] |
| 1000/10000 | Not planned (P3-01 prefix stress) | 1.692 [1.682–1.695] | Not planned (P3-01 prefix stress) | Not planned (P3-01 prefix stress) | Not planned (P3-01 prefix stress) |
| 10000/10000 | Not planned (P3-01 prefix stress) | 15.322 [14.979–15.464] | Not planned (P3-01 prefix stress) | Not planned (P3-01 prefix stress) | Not planned (P3-01 prefix stress) |

No p95 (n=5), no latency or cost pass target. High-active profiles measure pinned reads specifically, as E1 P3-01 requires separately observing Manifest work.

## Bottleneck and resource measurements

| Profile / operation | Authority prefix s | Manifest s | DB transition s | Write scope hold s | Acceptance prefix s | Peak authority RSS MiB | Historical codec-counted read+write MiB (overcounts replay) | Total Go allocated MiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 100/200 checkout | 0.014 | 0.004 | 0.005 | 0.000 | 0.000 | 14.980 | 1.388 | 70.452 |
| 100/200 pinned_version | 0.012 | 0.003 | 0.004 | 0.000 | 0.000 | 13.625 | 0.004 | 4.229 |
| 100/200 commit_1 | 0.032 | 0.010 | 0.010 | 0.025 | 0.020 | 15.230 | 1.393 | 237.969 |
| 100/200 update_one | 0.012 | 0.003 | 0.004 | 0.000 | 0.000 | 14.500 | 0.023 | 142.219 |
| 100/200 commit_5 | 0.116 | 0.010 | 0.093 | 0.076 | 0.070 | 15.125 | 1.424 | 238.850 |
| 1000/200 checkout | 0.412 | 0.029 | 0.363 | 0.000 | 0.000 | 15.297 | 0.817 | 85.363 |
| 1000/200 pinned_version | 0.412 | 0.029 | 0.362 | 0.000 | 0.000 | 15.250 | 0.004 | 26.426 |
| 1000/200 commit_1 | 0.236 | 0.086 | 0.094 | 0.159 | 0.155 | 15.605 | 0.821 | 296.882 |
| 1000/200 update_one | 0.079 | 0.029 | 0.032 | 0.000 | 0.000 | 15.309 | 0.023 | 164.433 |
| 1000/200 commit_5 | 2.325 | 0.085 | 2.156 | 1.554 | 1.548 | 15.746 | 0.852 | 297.369 |
| 10000/200 checkout | 0.674 | 0.273 | 0.186 | 0.000 | 0.000 | 34.234 | 1.035 | 305.750 |
| 10000/200 pinned_version | 0.617 | 0.278 | 0.183 | 0.000 | 0.000 | 34.242 | 0.004 | 244.646 |
| 10000/200 commit_1 | 1.802 | 0.818 | 0.538 | 1.207 | 1.203 | 34.770 | 1.039 | 954.221 |
| 10000/200 update_one | 0.599 | 0.273 | 0.180 | 0.000 | 0.000 | 34.328 | 0.023 | 382.284 |
| 10000/200 commit_5 | 1.795 | 0.825 | 0.517 | 1.195 | 1.189 | 34.754 | 1.070 | 954.996 |
| 1000/10000 pinned_version | 1.473 | 1.384 | 0.042 | 0.000 | 0.000 | 26.656 | 0.004 | 665.944 |
| 10000/10000 pinned_version | 15.103 | 14.636 | 0.214 | 0.000 | 0.000 | 53.238 | 0.004 | 6332.620 |

Medians of individual per-operation aggregates. Spans are inclusive and may overlap; do not add them. Write hold includes repository lock acquisition aftermath through commit/rollback; acquisition latency metrics include SQL round trip, not pure server wait. **Review correction P2-01:** these pre-fix values count codec invocations, including internal frame replay, so they are not exact application transport bytes and are not valid wire-efficiency comparisons. Preserve raw records and all original timing medians. Corrected metrics/2 counts actual SSH plaintext pipe endpoints; require two-sided equality on completed tagged exchanges. No encrypted-network byte claim. RSS is process max, not aggregate container memory; total allocation is cumulative, not live memory. Detailed raw samples also contain observed DB row/value bytes (not physical I/O), authorization/lock timing, CPU/GC count and pauses. No persistent telemetry.

## Fixture storage and setup

| Profile | Revs | Transitions | Live bytes | Unique retained bytes | Logical version bytes | Metadata bytes | Unique content count | Setup median s |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 100/200 | 100 | 695 | 1424384 | 1999872 | 4262912 | 4492 | 279 | 0.175 |
| 1000/200 | 1000 | 5195 | 1424384 | 4769792 | 30024704 | 45893 | 665 | 0.594 |
| 10000/200 | 10000 | 50195 | 1424384 | 21331968 | 287657984 | 468894 | 2976 | 4.423 |
| 1000/10000 | 1000 | 14950 | 71673856 | 1999872 | 100059136 | 45893 | 279 | 3.196 |
| 10000/10000 | 10000 | 59950 | 71673856 | 1999872 | 358104064 | 468894 | 279 | 17.662 |

Content distributions use 1/4/16 KiB; full records include duplicate-vs-unique counts and actual heap/index/total relation sizes (including TOAST) for the whole disposable database at each fixture creation. Multiple scopes and previous trial updates coexist; no misleading precise per-Strand physical amplification is inferred from these whole-DB sizes. Retained logical-version bytes divided by unique content bytes is a reuse denominator, not physical disk amplification. Exact isolated single-scope physical amplification remains a follow-up measurement.

## Explicit L1 outcomes

| Campaign | Actual result | Disposition |
|---|---|---|
| 100/1,000/10,000 × 200 | 75 successful measured ops; first-pass pre-Verify RETRYABLE, remaining four repeats independently completed | Measured, retain original failure |
| 1,000/10,000 × 10,000 active assets | 10 successful measured pinned-path reads; 15.322 s median at 10k×10k, Manifest 14.636 s | Measured; optional 100k×10k not run: estimated scale beyond 60s idle if unoptimized; not a measured pass |
| Slow Verify SQL | 186 actual EXPLAIN ANALYZE executions, existing indexes used, did not reproduce rare stall | No speculative tuning; capture live wait/phase trace on recurrence |
| 100,000/100,001 authority entries | Actual PG PASS in 43.01 s, exact cumulative acceptance/reject/recovery | Authority part verified |
| Full 100,000-entry local checkout (original) | Actual `RETRYABLE` after 900.006 s, no READY; later local exact/extra entry checks not executed | Original failure retained |
| E4-R targeted capacity correction | 623.808 s OK/READY; full status/diff/freeze/no-op and 100001 physical excess rejection, exit 0 | [Candidate blocker corrected](E4-R-results.md), historical first successful re-test |
| Final review follow-up | source 3e98db2: wire 5/5 exact bilateral, strengthened capacity 618.751 s READY, exact pins/empty changes/no-op/physical excess/unchanged SQL manifests, exit 0 | [Both review conditions passed](E4-R-results.md) |
| 100,000 max metadata history | Actual full Verify 7.024 s; unbounded JSONL 100,000/100,000 rows exactly 34,678,660 bytes in 10.629 s; explicit 100,000 limit same size/count 10.529 s; JSON complete under cap | Verified compact discovery at exact L1 max |
| Historical windows and metadata | exact R5000..R4901 and R4900..R4801, genesis, exact Message/Context at R1/R50000/R100000; invalid/oversized --limit codes 2/8 | Verified selected boundary; separate 10k fixture/window equivalence, concurrent max-history revocation and max+1 acceptance not executed at this scale |
| Formal 39 Must, RDS, backup/fenced loss, actual consumer J-* | no new formal credit or RDS/consumer deployment | E5/independent release gates remain separate |

## Recommendations for independent review

1. **Review completed E4-R local checkout correction**: actual 900-second bounded failure plus 732.2 GB cumulative allocation, ~817 s client CPU and <0.15 s manifest validation prove the dominant bottleneck is local materialization rather than SQL/network. Source shows repeated growing full-state serialization and replace/fsync per directory. Review a bounded append-oriented durable action journal, exact intent binding and per-action identity/ordering; preserve all original recovery safety predicates and explicit failure, no silently truncated or permissive resume. E4-R re-tested these boundaries with actual success on e5781b6; see the [separate report](E4-R-results.md).
2. Do not enlarge the 60-second inactivity threshold or add speculative PostgreSQL indexes for the rare Verify stall. At identical-scale synthetic reproduction the original SQL used existing indexes and median batch <0.5 ms. Slow successful Verify spans were DB transitions-dominant; actual failure had no authority completion. Capture live wait and per-batch trace on recurrence; separately review explicit progress signaling if legitimate heavy operations exceed the inactivity threshold.
3. High-cardinality manifest verification dominates the 10k×10k path. Investigate in-memory data structures only after reviewing the required per-revision final manifest invariant; no persistent cache/projector, skipped validation or numerical performance gate. Maximum 100k×10k stress is optional if feasible; retained current evidence does not establish this combination.

**Review disposition:** E4 engineering measurement PASSED on reviewed correction and required actual two-trial evidence. Keep the original failure and residual unexecuted §3/§7 combinations explicit. Owner authorized merging PR #16 after final report checks, then completing PR #17 and full Repository clone/synchronization before E5; no actual RDS or release authorization.

## Evidence artifacts

- [Base first batch and failure](e4-evidence/base-a066a60.jsonl)
- [Independent continuation](e4-evidence/base-tail-808b735.jsonl)
- [High active-cardinality](e4-evidence/cardinality-808b735.jsonl)
- [Transition SQL diagnostic](e4-evidence/transition-query-diagnostic-6fb2f6e.json)
- [Actual capacity timeout](e4-evidence/capacity-6fb2f6e.json)
- [E4-R actual capacity success](e4-evidence/capacity-e4r-e5781b6.json)
- [100,000 history verification markers and raw output fingerprints](e4-evidence/max-history-6fb2f6e.txt)
- [Local case/remaining evidence inventory](E4-local-evidence.md)

- [Final review-response wire and stronger capacity evidence](e4-evidence/review-3e98db2.json)
