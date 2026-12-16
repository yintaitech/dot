# Joint Scale-01/02 calibration — initial clone performance gate

> **2026-12-16 · Repo-Local-01 V0.2 (G-RL OPEN).** Historical implementation/measurements retained, including old whole-Repo Update. V0.2 retires full update/global local claim, persistent catalog and name remap; remote Catalog/full snapshots retained. Old formal runner plan invalid for new candidate, no new tests or capacity claim. See [current candidate](../dd/Repo-Local-01.md). Prior contradictory local-layout/CLI text and old performance results are historical. No implementation or scale authorization.

2026-12-16 BJT. Owner approved 1k/10k calibration and then explicitly paused formal 120k/200k at 08:00. At 08:01 the owner prioritized speed for one-time initial whole-Repository clone, accepting reinitialization on failure. No formal scale, longitudinal, production changes, or merge has been performed.

## Exact executed sources and results

- 1k first calibration: commit 0970dcd48f45fef0d3bea66e7155565ce1345651, tree cbbeca52c4334b720b869de7fc859fec67870962, isolated evidence directory dot-scale-1000.HocQHX/evidence. PASS, source-only instrumentation fixture.
- 10k calibration: commit 6f8cad9f44a716e997f5008fabea5324c9b8347d, tree ff95fb0dd8deb90f4c3027b60631a753165be0ee, [Foundation #174](https://github.com/yintaitech/dot/actions/runs/49674810021) PASS, isolated evidence dot-scale-10000.odHGhZ/evidence. PASS.
- 1k focused stage-timing diagnosis: commit d713a8608ceb685edbcb66f5bcc2dbca9f4afd6e, tree a8464072803150d8cfc19dd1772b5b0aca2d97ca, [Foundation #175](https://github.com/yintaitech/dot/actions/runs/49676211241) PASS, isolated evidence dot-scale-1000.nfMXRY/evidence. PASS. This is an independent diagnostic; earlier samples remain unchanged.
- Exact source provenance, tested binaries, raw logs, manifests, actual CLI output, client/authority transport statistics, and independent PostgreSQL EXPLAIN JSON retained on original TEST. Each run: 4 CPUs/8 GiB in an isolated PG/SSH fixture. No production data or existing service touched.

| actual workload | 1k first | 10k | 1k diagnosis |
| --- | ---: | ---: | ---: |
| local empty workspace registration | 25.940 s | 251.642 s | 23.567 s |
| remote full clone, nonempty content | 60.998 s | 607.806 s | 60.496 s |
| remote unchanged update | 1.366 s | 11.079 s | 1.365 s |
| remote changed + new (1% each) | 2.517 s | 22.395 s | 2.617 s |
| initial actual SSH sessions | 17 | 158 | 17 |
| unchanged actual sessions | 1 | 1 | 1 |
| changed/new actual sessions | 2 | 5 | 2 |
| final exact verified customers | 1,010 | 10,100 | 1,010 |
| initial clone client peak RSS | 23,752 KiB | 38,476 KiB | 23,568 KiB |

Initial 10k clone allocated 391,155,712 bytes and 110,611 owned inodes; SQLite DB 18,063,360 bytes. Mixed update final 395,800,576 bytes, 111,717 owned inodes, DB 18,984,960 bytes. Independent local physical 10k fixture 303,923,200 allocated bytes and 90,008 owned inodes, DB 15,572,992 bytes (different workload). 1k first global free-block/inode differences invalid due unrelated host activity, not used as owned storage. All registered/workspace/asset independent exact checks and final Registry verify passed. Actual client/authority transport byte totals agree. 10k initial clone transferred 17,919,717 bytes both directions (protocol included).

10k actual SQLite publication writer hold upper / independent first lock acquisition wait: fresh 960.3 / 1,029.4 ms, reserved refresh 285.5 / 328.9 ms, registered refresh 166.4 / 178.8 ms; actual overlap, all independent registrations succeeded. These are not a claim about 120k.

## Bottleneck: actual 1k tagged client stage spans (60.469842 s CLI wall)

| nonoverlapping stage | elapsed | calls | percent client wall |
| --- | ---: | ---: | ---: |
| collection_batch_apply_member | 48.506326 s | 1,000 | 80.22% |
| collection_batch_fetch | 11.018994 s | 16 | 18.22% |
| collection_local_observe | 0.551496 s | 2,000 | 0.91% |
| collection_publish_total | 0.094120 s | 1 | 0.16% |
| other | 0.298906 s | — | 0.49% |

The collection writer upper 0.094064 s is nested in publication (not added). Authority process wall sum 7.876430 s across 17 sessions is not additional to client wall; catalogue capture 0.004527 s, 1 ordered member query/1,000 rows; client CPU 8.630 s, authority CPU sum 2.608 s. Actual 1,792,657 total bytes on both directions. Client apply spans include registration, per-member protected base staging, fsync/snapshot publication and verification, not a standalone fsync-only estimate. Current code routes each already verified batch member through ordinary checkout coordinator, including individual root/registration intent transitions and durable per-member recovery. The independent empty workspace registration results corroborate that fixed per-customer local work dominates. 25.94s/1k is not subtracted from the clone time because those are independent tests.

At 10k measured slope, 100k initial clone would be ~101 min and 120k ~122 min; empty local registration alone ~42/50 min respectively. This is extrapolation, not formal capacity evidence. Unchanged and mixed update performed substantially better and must retain existing semantics.

## Candidate fast initialization (design proposal only)

- Apply only when the complete target collection is new/empty and unregistered. Existing READY or pending business state must not enter this path, and ordinary Strand checkout/update/commit/recovery retain their contracts.
- Reuse bounded authenticated catalog/snapshot reads, version pinning, content and permission checks. Stage actual live and protected bases and correct per-workspace metadata in exclusive initiative-owned storage. Do not publish individual initialized workspaces as available to the agent before the collection is verified and durable.
- Reserve capacity and bind identities in set-oriented batches; avoid repeated opening Registry and per-customer INITIALIZING/CREATING/recovery journal publications. Avoid repeated sync of shared parent directories and per-member durable transition records; persist final files/metadata and necessary parent directory entries in bounded batches. Do not disable durability of successful published results. Keep an explicit collection-scoped final publication intent for filesystem/SQLite visibility ordering and crash after rename.
- On interruption, only an independently proven, exact initiative-owned unpublished namespace can be reclaimed/reinitialized. Do not remove existing rooted or READY content, a pending commit, unrelated registrations, or arbitrary paths. Keep global quota claims consistent and block readers of unfinished init. Pin, SHA, manifest, root and slot identity, no extra children, role/scope and final publication must match before READY; preserve exact trusted registry verification.
- Target initial clone <=20s/1k and <=200s/10k as aspirational calibration exit gates (roughly 3x faster), not a promise or confirmed capacity. With initial fetch currently ~11s/1k, optimizing local application has the greatest leverage; target requires roughly 85% reduction in the existing local cost if transport remains constant. Measure application and durability subphases; only consider bounded overlap/parallelism if still needed.
- Preserve primary safety tests: wrong pin/content/authority, interrupted before/after final publication, partial transfer, invalid manifest, concurrent namespace conflict, capacity reservation/rollback, inability to see partially initialized children; clean ordinary update/commit/recovery regressions. Use disposable 1k/10k same workload, stage timing and RSS/inode/disk bounds. Do not launch formal 120k/200k until user decides and amended implementation is reviewed/validated.
