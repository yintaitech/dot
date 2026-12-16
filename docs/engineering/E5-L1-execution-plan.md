# E5.3D · L1 boundary and durability execution plan

Owner requested work begin 2026-12-16. Preparations against reviewed PR26 `059bdbd02055d7fd2e3b5950faf29865eeb758e2`; re-pinned to actual approved squash merge `7b62993af635dd201d065675db5a7b404524e491` (identical tree). Owner requires E5.3D, then ARM-01 implementation/acceptance, then E5.4 on the combined final tree. No change to DD-05 L1 limits, core runtime, 39 Must definition or the previously accepted 10k Repository calibration. No claim of PASS from preparatory code or historical different-path evidence. See [E5-Must-evidence](E5-Must-evidence.md) for the original 22-row mapping and its separately recorded historical evidence.

## Disposition and execution order

1. D1 bounded exact pairs and existing evidence: file bytes, canonical paths, CLI actual metadata, live asset and logical-byte caps; protocol bounds; no immediate repetition of proven exact pair cases. Existing unit/PG/SSH fixtures first, synthetic disposable files only. Report command exit/status, real accepted/rejected authority row sets and independent content/hash oracle. Product defects discovered are focused changes for review, not weakened test inputs.
2. D2 current Repository-local protection, projected Update and single-Strand physical-entry exact boundaries (100,000 entries is a file/directory limit, not the cancelled 120,000 Repository/Strand scale workload). No full E4 performance sample repetition. Use bounded isolated Linux ext4 with sufficient free bytes/inodes and record actual costs; do not run destructive workload on a workstation or production server.
3. D3 history maximum and resources: exact 100,000 Revision, 1,000,000 transition history cap and relevant max-history concurrency/permission/corruption combination. Prefer existing independent loader and one real legal/rejected accepting operation per boundary, not 100k real Commit operations; preflight setup independently, resource/disk/time budget, stage fixture separately from Foundation if substantial. Client verified staging, server spool and JSON aggregate limits are distinct. No false complete on oversized, corruption, timeout, withdrawal or incomplete stream. Observe declared concurrency/time policies without retesting already measured timers absent applicability gap. Report blockers and resource budgets, don't reduce boundaries to fit a run.
4. D4 source and fault evidence: inspect selected publish intents, pending/terminal and per-file+parent fsync dependency, crash/SIGKILL boundaries, ordinary PG durability assumptions and existing fixture proof. Exact unexpected storage capacity exhaustion tests only in isolated bounded filesystem or test-only injection; physical power-cut and real storage-controller proof separately scoped and unexecuted unless independently reviewed and explicitly authorized. Existing `nobarrier,data=writeback,commit=30` calibration is performance evidence only; never generalize to physical persistence.

| ID | Current planned disposition (not a verdict) |
|---|---|
| L01 | Exact 16MiB/+1 ordinary file client/authority/read and cross-mount applicability; preserve special/symlink evidence. |
| L02 | Exact path 1024 bytes, component 255, depth 32 (one variable each); safe path, no normalization; preserve old actual path evidence. |
| L03 | Review existing exact 64KiB/rule-count tests, not rerun. |
| L04 | Exact live 10k/+1, legal delete then addition reopens capacity, exact accepted state; no bulk Repository trial. |
| L05 | Exact live 256MiB/+1 across legal bounded transactions; old state and exact read, not repeat L08 64MiB boundary. |
| L06 | Review historical authority exact 100k manifest entry proof and current content path; L09 local distinct. |
| L07–08 | Review existing actual 1000/1001 changes and 64MiB/+1 transaction controls. |
| L09 | Current Repo-local 100k single-Strand physical entries exact/+1 and projected local ignored/untracked preservation; reject before base/live mutation. |
| L10 | Exact E/W count and encoded record bound, preserve local state. |
| L11 | Actual CLI argv 4096/4097 message, 32768/32769 context and absent/empty; NUL lexical/source constraints; exact old commit metadata on read. |
| L12 | Independent existing maximum history fixture; attempt next accepted change, no new Revision; original result and refs remain valid. |
| L13 | Independent valid 1m transition fixture + one rejected new change after cap; exact proposal and old result oracle. Preflight budget first. |
| L14 | Review existing exact wire frame and authorization boundary proof. |
| L15 | Exact control limit and legal streamed larger descriptor; avoid unnecessary reimplementation. |
| L16 | Exact machine JSON cap, JSONL alternative same fixed verified pin, no false success. Existing sink failure evidence separate. |
| L17 | Client verified staging cap and oversize, not server spool. Establish reachable path and independent guard evidence. |
| L18 | Reachable Base/freeze/Pending accounting; controlled disk/inodes exhaustion without lost local or pending. Do not duplicate existing arithmetic/sparse tests. |
| L19 | Server spool cap and cleanup; distinguish batch logical cap and local staging. |
| L20 | Actual active serve max 8 / ninth policy; current deployment admission config, independent business progress; no new global execution scheduler. |
| L21 | Reconcile configured connect/idle/total/SQL timers and unambiguous send boundary. Proven 60s/900s observations retained; no needless clock wait. |
| L22 | Review existing compact-log max proof; C confirmed exact independent 10k fixed ranges; max-history concurrent/revoked/corrupt combined checks are distinct from timing. |

## Gate

Independent review required for the resulting evidence (actual source/tree and CI or dedicated run, exact PASS/FAIL/BLOCKED/NOT_RUN). No general-purpose infrastructure, no cloud or production, no 120k/200k cancelled joint capacity test, no E5.4 3,000 true CLI longitudinal run until independent complete code review on final release tree. Never claim all 39 Must or physical power-loss durability based only on this planning table. Normal PostgreSQL restart E5.3B already independently reviewed; do not launch a new dedicated restart study.

First D1/D2 preparation: `e5_file_path_metadata_boundaries.py` L01/L02/L11 real SSH; `TestPostgresE5LiveCapacity` L04/L05 opt-in; `TestE5LogicalStreamEnvelope`, `TestE5StageStreamCapPlusOne`, optional `TestE5StageStreamCapExact`, `TestE5CatalogMachineAggregateBoundary` component; `TestE5ExpansionCarryAndWarningCardinality`, `TestE5ProtectedChargeReachableBaseFreezePending` small local proof; optional `TestE5LocalPhysicalScanAndUpdateProjection` and `e5_local_capacity.sh` exact current single-Strand scan/checkout. All are new candidate tests; distinguish client scan vs authority acceptance and component vs integrated evidence. No physical ENOSPC or 2GiB exact acceptance asserted. See [transport boundary evidence](E5-transport-boundary-evidence.md) and [durability audit](E5-durability-audit.md). The existing Dot CI manual `acceptance_profile` explicitly selects `live-boundaries` (PG L04/L05 + 512MiB counted stream component) or `physical-boundaries` (L09 current checkout/scan/projection), `longitudinal` is a distinct deliberate opt-in and default is foundation only. Regular PR CI never runs the expensive opt-in tests. No new workflow or service. For 100k Revision/1m transitions use separate gated synthetic canonical SQL loader with small content; 100k one-change revisions and 2k×500 changes respectively isolate limits. Not executed in this PR preparation; must prove scope and preflight elapsed/disk budget.
