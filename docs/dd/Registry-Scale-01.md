# Registry Scale-01 — client metadata directory (design candidate)

**Status:** design review pending; no implementation or capacity claim. Baseline main a0d2065d1131996eb52e0a8759a9eb9de52d301b (PR18 complete collection and PR19 identity management merged). Owner decision 2026-12-15 22:18/22:20 (UTC+08): design for more than 100,000 customers, candidate 120,000 workspaces. First replace client Registry only, then separately study complete remote catalogue and bulk/incremental transport. No production historical Registry exists, so no JSON-to-SQLite migration tool: initialize a clean v2 Registry and recreate disposable fixtures.

Existing 39 Must, E3/E4 evidence, single-Strand commit, exact history, pending identity and controlled-loss recovery remain unchanged. This is a proposed targeted DD-03 amendment: the local registry may be a transactional **metadata** database, never a second remote history/data authority.

## RS01-01 · What is actually limited

| Existing source | Boundary | Consequence |
|---|---|---|
| internal/workspace/record_linux.go, record_json.go | 32 MiB protected record payload | One v1 JSON registry for all local registrations plus collection pins/watermarks; not asset byte capacity. |
| internal/workspace/registry_linux.go, registry_capacity_linux.go | shared history.MaxEntries=100000 registration count plus projected final/transition capacity | Safe rejection after PR18; no 100k registered-workspace capacity claim. Each growth parses/rewrites full registry; repeated registration and slot scans grow across collection. |
| internal/wire/catalog.go | MaxCatalogRows=100000 | Remote complete catalogue cannot describe >100k members; Scale-02 separate. |
| internal/store/repository_catalog.go | sequential per-Strand lock/head/name queries | Large complete remote list can be expensive; no measured 100k catalogue. |
| cmd/dot/log_linux.go, collection output | 32 MiB aggregate JSON; wire MaxSpool=512 MiB | Large machine output needs explicit bounded streaming; no partial completion. |
| internal/history/history.go | per-Strand 10k live assets, 100k entries/revisions, 256 MiB live bytes; 16 MiB per asset | Unchanged; registry membership count is not per-Strand manifest or history count. |

The customer count limit and JSON metadata overhead are separate from actual business data. Illustratively, 10 MiB/customer × 120k is ~1.2 TB of live data before protected bases and scratch. Registry scaling alone says nothing about disk/network capacity. Scale-01 uses synthetic empty/minimal workspaces in private test filesystem; no claim full 120k remote onboarding. Define independent local Registry membership limit, candidate 200,000 registered/reserved workspace rows per client, physical acceptance floor 120,000; test exact 200k metadata boundary separately. Retain existing per-slot record protections, per-Strand limits, authority ACL and no global Repo Revision.

Non-goals: remote catalogue protocol, SQLite as authoritative asset storage, server/RDS schema, Principal management, DotHub, local full-text indexing, complete historical download, cross-Strand commit, new Agent isolation runtime, production implementation, long-test/E5.

## RS01-02 · Decision: embedded SQLite metadata

| Option | Assessment |
|---|---|
| Raise JSON cap | Small diff but O(N) rewrites and global reservation obstruction remain. |
| Shard JSON / one file per member | Reduces bulk writes, but cross-collection uniqueness, overlap, watermark and crash-safe lookup require another transaction/index protocol. |
| Embedded SQLite | Indexed identity mapping, row-level changes and short transactions with established journaling. No TCP daemon or new service. **Recommended.** |

Existing client builds with CGO_ENABLED=0. Driver selection is an implementation gate: evaluate maintained pure-Go driver supporting pinned Go/Linux amd64 and arm64 if required, reproducible offline build, dependency/license inventory and actual no-CGO build. No driver selected or added by this document.

Same-host local ext4 protected directory only. WAL + foreign_keys=ON + synchronous=FULL on each connection (verify actual PRAGMAs and driver behavior), bounded busy timeout and WAL checkpoint policy; no network filesystem. SQLite has one writer at a time, transactions must be short. WAL and shm in protected registry directory; count them against disk budget. Never copy only database while active; checkpoint under quiescence or use verified backup. Durability depends on storage guarantees; SIGKILL is not proof of arbitrary power loss. Sources: [SQLite WAL](https://www.sqlite.org/wal.html), [isolation](https://www.sqlite.org/isolation.html), [PRAGMAs](https://www.sqlite.org/pragma.html).

Security:
- Root-owned client config chooses protected private Registry location and physical parent identity; no CLI/environment override or state discovery from .dot files. Missing/corrupt DB fails closed except explicit trusted empty initialization.
- Verify owner/mode, regular/no symlink/hardlink for database and existing sidecars; no-symlink ancestors, same mount, check before/after open, sidecars confined to protected directory. Trusted host excludes Agent from DB, slots, credentials, locks, WAL/shm and unselected writable siblings. No filesystem authorization claim from SQL metadata. Fixed parameterized SQL, no arbitrary extensions, caller-supplied triggers or external ATTACH; pin schema identity/version.
- Validate schema and foreign keys on open; full logical/physical integrity verification at explicit verify/recovery, not every point lookup. SQLite never authorizes remote operations: Authority checks effective Repo role; per-workspace protected slot remains source of accepted base, freeze, pending and finalization. Never fabricate terminal receipts or rebind original identity.

## RS01-03 · Logical schema and invariants

Use binary UUID (16 bytes), canonical path bytes with BINARY equality, bounded UTF-8 label/path. Preserve unsigned identifiers losslessly (SQLite signed integer insufficient for arbitrary uint64 inode/device/mount; canonical decimal or fixed 8-byte blob). Logical table contracts, not executed DDL:

| Table | Identity and essential metadata | Invariants |
|---|---|---|
| registry_meta | format/schema version, registry ID, trusted parent identity, resource profile | exact initialized identity; mismatch fails |
| registration | workspace UUID PK; unique canonical root path; physical root/slot identities; Repo/Strand/principal/profile/original authority; optional collection ID; phase | never relabel/reuse slot/adopt arbitrary live files; same remote Strand can have multiple separate local workspaces |
| registration_intent | workspace UUID FK, exact root/parent, staged root inode, slot identity, original pin, expected initial record, step | per workspace/path, not global Creating; survives crash; only exact retry completes |
| collection | UUID PK, unique root path, parent/root/staged identities, original binding/principal/profile, plan/latest observed pointers and state/barrier | container not Strand; exact planned child UUID path only; no implicit rebind |
| catalog_generation | collection ID + generation UUID, source scope/binding, verified count/digest, sealing status/purpose | staged rows cannot become active until complete; sealed immutable |
| catalog_member | (generation, Strand UUID) PK, display name, pin revision/sequence | independent pins and monotonic sequence/ID; not second accepted base |

Unique physical identity across roots/slots/collections (shared physical_binding namespace or equivalent transactional constraint, not unchecked cross-table uniqueness), unique path, indexed ancestor equality / descendant prefix range probe with slash boundary, no case-folding alias. Reserve paths and check overlap under one write transaction. Only collection container may contain Strand roots and child path must be exact UUID. Binding/scope from registry must agree with slot, and existing original authority association retained on same-lineage approved successor. No remote same-name conflation. Query registered roots and missing members by index; no whole-registry slot enumeration during a point lookup.

Store catalog as sealed generations, not giant JSON. Scale-01 still uses original complete <=100k wire catalogue; validate actual complete result before staging rows in bounded chunks. Check independent canonical count/order/digest and source binding, atomically select plan/latest pointers only after verified seal. Compare complete fresh observation against plan and latest observation (anti-join missing member, compare sequence/revision). Old plan remains pinned while materializing; explicit refresh cannot discard watermark. Separate latest pointer can be dropped only when new plan subsumes it. A partial page/row count/flag alone never means READY. If new observation cannot be retained, leave old plan recoverable, durably block only collection (PR18 behavior); no false absence or forgotten watermark. GC only verified unselected temporary generations, no history/live data deletion.

## RS01-04 · Publication, concurrency and recovery

SQLite transaction is not a combined transaction with filesystem rename. Keep explicit reservation and recovery steps:

1. Short BEGIN IMMEDIATE: validate disjoint scope/path and parent anchor, allocate immutable workspace UUID and exact original profile/principal/pin; reserve before any physical directory creation.
2. Create exclusive empty staged root in trusted same-mount protected directory; fsync; record exact inode. Crash before inode record: resume only exact reserved provably empty staged root, otherwise block.
3. No-replace rename staged root into anchored parent; fsync live/parent/staging dirs. Verify inode and record INITIALIZING slot reservation. Crash before/after rename checks actual staged/live inode, never guesses or adopts ambiguous files.
4. Existing exact slot record publication (fsync file and directories, verify identity); short DB commit marks REGISTERED. Unknown commit means re-read durable intent/row, never claim success. Existing child checkout/update/commit/freeze/resolve slot coordinators and journals unchanged.
5. Clean only verified unselected empty scratch. Incomplete exact operation resumes or blocks affected path; disjoint workspaces progress independently. Corrupted/missing DB denies all registration use, not implicit re-register. Controlled-loss rules unchanged and no fabricated remote outcome.

One writer with short serialized admissions; per-workspace stable lock across materialization/recovery, no registry DB transaction or global lock over network or long scans. Collection coordinator lock scoped to exact collection; independent collections and disjoint workspaces can proceed; same path never double allocated. Lock order fixed and no recursive acquisition; query revalidation before mutation checks stored identity/generation and actual root/slot. Trusted editor quiesces all externally writable paths involved in integrity scan; Business Harness later provides selected-customer write and all others verified read-only. Retain physical verification, no claim cache alone proves files unchanged.

Capacity admission separately checks row count, disk/inode headroom, DB and WAL quota/resource envelope before irreversible plan/reservation, keeps existing recoverability when new plan cannot fit. Per-member intents prevent one pending reservation from blocking unrelated workspaces; no guarantee arbitrary exhausted disk can finish. Full-corrupt registry remains unsafe. Retain single Strand record size limits; SQLite metadata must not inherit 100k per-Strand file-entry count as a customer ceiling.

## RS01-05 · Clean initial deployment, no legacy migration

Owner confirmed no production historical Registry. Do NOT build JSON-to-SQLite importer, dual read/write, compatibility adapter or migrate per-workspace state file format. Initialize fresh v2 database explicitly in trusted empty protected location, transactionally initialize and fsync before use. Update disposable fixtures to synthesize v2. Old v1 nonempty registry, unexpected protected slots, pending/unknown request or nonempty live workspace: stop with recovery/format-required diagnostic; never silently reset or lose old data. Do not auto-initialize if database is missing or corrupted. Future genuine legacy presence needs a separate decision. Current baseline test evidence preserved, old synthetic fixtures can be independently regenerated.

## RS01-06 · Candidate acceptance protocol (freeze before execution)

Use disposable ext4, protected isolated synthetic fixtures, pinned source, Go toolchain and SQLite engine, actual local roots and fault injection. No paid resource provisioning or real customer data. Check available disk/inodes/CPU and protected paths on TEST before large run; 120k real root+slot+lock/state+base directories may need >1M inodes. Estimate and reserve from measured small fixture; insufficient capacity reported, not hidden by shrinking workload or modifying live storage. Fixed run after independent code review, no repeated retry to conceal instability.

| Scope | Workload and oracle |
|---|---|
| Calibration | 1k / 10k local workspaces, exact synthetic UUIDs, multiple repos/collections, duplicate labels and paths. Compare v1 at matched feasible sizes; measure p50/p95/p99 root lookup and registration, DB/WAL bytes, RSS, peak scratch and inode usage. |
| Physical acceptance | 120,000 real distinct registered root directories with actual protected slots and synthetic empty/minimal verified bases; independent mapping/inode/UUID/scope/original-binding/pin oracle, sample actual byte and pending checks. Record elapsed and throughput. No remotely downloaded 120k-customer claim. |
| Metadata boundary | 200,000 registered/reserved metadata rows and 200001 denied without mutating old state, independent count; only metadata evidence, not physical 200k claim. DB/disk quota exhaustion preserves prior admissions. |
| Complexity and performance | Inspect EXPLAIN QUERY PLAN and instrument row/byte work; point lookups use indexed equality/range without full registry/slot iteration. Candidate p95 point lookup 120k ≤3×10k; per-member registration median 120k ≤2×10k on same host. Set absolute ceilings and disk/inode budget from calibration *before* fixed large acceptance, not retrospectively. No quadratic global rewrite. |
| Fault and governance | SIGKILL before/after intent, mkdir/identity, rename, slot/fsync/final DB publication; exact retry, wrong identity/lineage, competing path/overlap/slot inode, same vs disjoint root/concurrent collection, disk full/WAL sync error, stale catalog regression, corrupt/missing database, old nonempty registry, unexpected root/sidecar/symlink/hardlink. No false READY or lost pending; disjoint legal workspace can operate when one interrupted, with actual remote regression as applicable. |
| Prior regression | Existing real PG/SSH collection, approved succession, E3 interrupted checkout/update/freeze/commit/result/resolve, Principal management and complete Foundation. No changes to 39 Must credit or earlier experiment decisions. |

Do not count an SQL row insert as physical workspace registration. State explicitly which observations are real filesystem, real SSH/PG, metadata-only, simulated or skipped. No physical power-loss claim from SIGKILL. After design approval, implement Scale-01 only, get independent code review before fixed large acceptance and finalize evidence. Do not run 3,000 Revision longitudinal or E5 merely because the client directory changed.

**Design review decisions:** RSG-01 SQLite client metadata and independent row capacity; RSG-02 clean initialization/no migration; RSG-03 indexed identity schema, isolated per-root intent and local trust boundary; RSG-04 120k physical, 200k metadata and preflight calibration/acceptance. No code or execution authorization inferred from this document.

## Repo Scale-02 — later independent design

Remote catalogue capped at 100k and repeated PostgreSQL HEAD queries. Candidate: one validated set-based SQL snapshot of authorized repository membership plus exact head identities, bounded canonical streamed records, count/digest/END; no partial success, no unbounded lock over output; fresh ACL verified at existing protected stream boundaries. Distinguish transport batching from inconsistent independent pagination; no global Repo Revision. Separate Repo/member catalogue byte/count ceilings from single Strand limits. Verify 120k synthetic remote customers, exact scope/count/pin oracle, concurrent create/head/revoke, interrupted stream and durable observed watermark.

Whole clone currently one SSH exchange per changed/new Strand. Measure startup and evaluate bounded connection/batch reuse while retaining independent pins, existing content digest verification, legal publication, revocation and recovery. No unrestricted resident runtime. Repo status needs true bounded JSONL or explicit summary/filtered browsing; aggregate 32 MiB cap is not customer count. Fixed initial clone and 0 changed / 1% changed / newly created customers; exact bytes, local verification, time/disk/inodes, no mistaken absence when partial. Separate design, budget and code-review gate after Scale-01. E5 real RDS and release remain separately authorized.
