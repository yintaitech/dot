# Repo-Fast-Init-01 — first whole-Repository clone performance design

**Status: SUPERSEDED / PAUSED (2026-12-16 09:06 UTC+08). Not an implementation candidate.** See [Repo-Local-01](Repo-Local-01.md); do not implement the global bootstrap table, global reservations or Slot promotion in this historical alternative. Owner decision 2026-12-16: an initial repository clone is a one-time initialization, restarting it after failure is acceptable, and speed is the first performance priority. At 08:00 formal 120k/200k acceptance was explicitly suspended; at 08:08 owner selected detailed design review before implementation. This document extends PR #21 without revising reviewed product code or changing historical results. See [actual calibration and bottleneck report](../engineering/Repo-Scale-02-calibration.md).

## 1. Why a separate initial path

Current whole-repo clone batches remote snapshot reads but applies each snapshot via ordinary checkout. The latter deliberately reserves and advances a root creation claim, initializes a protected workspace slot, writes and verifies a base generation, publishes a resumable checkout intent, materializes live files, and commits exact READY state. It reopens Registry/slot state and syncs shared parent directories at individual boundaries. Those guarantees are valuable for an existing workspace but needlessly expensive when all newly created children are still disposable until the entire Repository is initialized.

| actual workload (4 CPU/8GiB isolated TEST) | 1k | 10k |
| --- | ---: | ---: |
| remote clone | 60.50 s (tagged diagnosis) | 607.81 s |
| local empty workspace registration (separate workload) | 25.94 s (original 1k) | 251.64 s |
| unchanged update | 1.37 s | 11.08 s |
| update 1% changed + 1% new | 2.62 s | 22.39 s |

1k tagged client spans: 48.506 s local per-member application (80.22%), 11.019 s authenticated snapshot fetch (18.22%), 0.551 s local observation, 0.094 s collection publication, 0.299 s other. Local application is the target; there is no evidence requiring a server index, protocol or timeout change. These are measured baselines; the targets below are not measured improvements.

## 2. Decisions for review

| ID | Proposed decision |
| --- | --- |
| RFI-01 | Replace *fresh collection initialization* only. Keep public clone command and existing per-Strand READY layout. Existing registered collection update, commit, checkout, recovery are unchanged. |
| RFI-02 | Fresh clone is a private collection-scoped build, not N individually published workspaces. No per-member durable progress or partial agent access. Restart from zero on unpublished build failure; preserve any durably verified catalog watermark for regression checks. |
| RFI-03 | Reserve membership and quota once. Build protected bases and live copies directly from verified exact snapshots with bounded file workers; one durable seal and final bulk registration transaction, not per-customer SQLite commits. |
| RFI-04 | Permit loss of unpublished build work after process/host failure. Successful clone retains complete authorization, byte/pin integrity and durability. Never delete an existing or potentially edited customer workspace as automatic recovery. |
| RFI-05 | Keep remote protocol and per-Strand resource limits. Add a minimal versioned local collection-level attempt record (Registry v4) to fence incompatible clients; no remote DB/authority schema change or production deployment. |
| RFI-06 | Safety regressions first; proposed 1k <=20s and 10k <=200s gates with unchanged workload. Record actual evidence, independently review before reconsidering formal 120k/200k. No formal acceptance in this phase. |

## 3. Entry, ownership, visibility

### Entry conditions

- Preserve public syntax: dot clone --remote ... --repository ... --workspace PATH (including supported name locator), existing output framing, repository Admin/Operator model and complete catalog wire. No new Agent-facing business configuration.
- Fast route only for an absent path under configured trusted WorkspaceParent with no existing collection, registered/initializing/pending/overlapping scope; or an explicitly identified fast-init retry with exact stored binding. Reject arbitrary nonempty directories, symlink, unknown root, cross mount, path substitution, unrelated registrations. Existing READY collection or legacy incomplete ordinary clone keeps original path/semantics; never interpret historical partial workspace as disposable. Empty Repo is valid.
- Reuse the collection path lock, Registry ancestor/descendant checks, profile, Authority lineage and principal. All creation/lookup/mutation routes must guard an active bootstrap reservation, including implicit location, direct workspace checkout/init/status/update/commit/freeze and protected-slot location. No route may convert its RESERVED claim into an ordinary CREATING or INITIALIZING child. Status reports INCOMPLETE and reason; unrelated repos remain accessible.
- The host contract is trusted editor, not a new OS sandbox. Same-UID arbitrary filesystem code may read what OS permissions permit. Keep staged data private and do not attach/expose target workspace to Agent before successful clone/verified READY. Dot CLI must gate every unpublished child. Do not claim filesystem rename and SQLite commit are one atomic kernel transaction.

### Registry representation and compatibility

Reuse existing global 200k claim quota, collection, sealed catalog generation/member tables, physical bindings, and RESERVED claims. Add one strict collection-specific protected clone_bootstrap record; explicitly bump Registry user_version to 4 with unchanged application ID. Fields: collection ID, unique attempt UUID, target path and parent identity, registry identity, active/original Authority lineage, principal/profile/scope, exact selected plan and observed generation IDs/digest/count, phase, private attempt/root and live/slot stage inode identities, sealed inventory digest/count/length and retirement state. Canonical identities only, no credentials or raw facts in intent. Bind uniquely to collection/path. Do not add per-member lifecycle schema. v3/v2/v1 and unknown schemas refuse open/create; no auto-reset/migration. Only dispose/recreate dedicated fixtures; actual nonempty Registry needs separate migration decision.

Collection-level state transitions (not 100k individual transitions):

    ABSENT -> BUILDING -> PREPARED -> PUBLISHED_CLEANUP -> READY
                |            |
                +--------> ABORTING/FAILED_CLEAN -> BUILDING (new attempt)

- BUILDING: sealed catalog, exact reserved membership and protected owned stage; no accepted child.
- PREPARED: complete verified inventory of intended READY layouts/data and final durability barrier; no normal access. Can complete exact collection-level publication or safely reset unpublished work.
- PUBLISHED_CLEANUP: final transaction converted every reserved claim, set collection READY; attempt record retains exact private cleanup identity only, does not block legitimate workspace operations. Retire after checking no referenced artifact.
- ABORTING: claims retained until known safe cleanup. FAILED_CLEAN: no unpublished artifacts or READY children; retain sealed catalog generation plus observed watermark and namespace reservation, permit fresh authorized retry with exact original scope under same lock. If remote catalog advanced, verify monotonicity and reserve updated members, reject shrink/regression. Never forget a durable verified newer observation. Before a fast initial catalog seal exists, incomplete stream can be discarded/refetched in this new fresh-only path; if seal exists, validate it before further fetch. Historical ordinary observation recovery is unchanged. This is a deliberate initial-only recovery tradeoff.

## 4. Batch staging and materialization

1. Use existing authenticated complete catalog framing/digest/EOF/exit, role/identity checks and independent fixed pins. Resolve repo UUID/name once; no global Repository Revision. Seal plan/observed, reserve all claim/quota and target namespace using existing bounded bulk operations. Reuse catalog no-regression checks. No network I/O in SQLite writer transaction.
2. Create attempt root within protected Registry bootstraps/<attempt-UUID>, mode 0700, exact inode recorded durably before building. Live subtree live/<strand-UUID>, slot subtree slots/<workspace-UUID>; both same configured ext4 mount as Registry and target, anchored dirfds and independently validated immutable paths. No symlink/hardlink/device/traversal adoption. Keep live and protected base as distinct ordinary copies; do not let workspace edits mutate the immutable base. Stage no child in normal workspace parent. Empty repo stages exact empty tree.
3. Reuse bounded snapshot protocol: max64 member session; independent network/logical target/base/metadata budgets and existing timeout/inactivity limits. Only expose a batch to private materialization after verified matching END/transcript, EOF and successful SSH exit. Match each snapshot to reserved workspace, exact scope, pinned revision+sequence and manifest/content. Reject mismatch, denial or broken batch before publication. No second refetch per member.
4. Build correct final READY shape directly in private staging, not by invoking ordinary checkoutSelected, repeated Registry opening, per-customer root/slot claim lifecycle, INITIALIZING/MATERIALIZING or per-file checkout recovery journal. Reuse pure verified manifest/base/state/envelope helpers. Stored RootPath is exact final absolute path; root/slot device/inode/mount captured from staging directories that will be renamed on same mount. Canonical final registration/state binds these verified identities. No synthetic accepted commit or business record.
5. Existing protected slot format stays: immutable checksummed state, slot lock inode, generations/<ID>/manifest and files, correct base reference and actual live files; pending/cleanup empty. Ordinary readBase, status, freeze/commit/update and Registry verify must accept same output shape after publication; test, not assume. Per-workspace claim-lock file in global Registry locks may remain lazy until ordinary post-READY use if existing semantics permit; slot lock file itself is required.
6. Bound one batch of results as now; serial batch fetch then a bounded materialization group of at most 4 independent members, join before next batch (measure serial vs 4 workers on same small workload). No unbounded workers, no simultaneous writes to same child; no global lock held across network/filesystem work. No new persistent cache. Account both live and protected copy + staging/memory/inode/slot inventory, actual free space and per-Strand limits. Reject insufficient capacity or cross-mount. Extra pipeline/transport concurrency a later independent optimization.
7. Write each final file once inside private namespace, validated bytes/path/mode, short-write checking; no durable intermediate progress. At build closure fsync final files/metadata once and directories bottom-up once using bounded work; no repeated shared parent sync per child. No global sync/syncfs on shared host filesystem, no SQLite synchronous=OFF, no claim of durable READY from OS cache alone. Earlier flushes allowed if bounded resources require. Collect actual file/dir sync count/time, SQLite transaction count and wall/held time, copy/verification spans.

## 5. Seal and publish one collection

Filesystem moves and SQLite commit cannot be one transaction; keep one recoverable collection boundary.

1. **Inventory seal:** stream bounded canonical records, ordered Strand IDs from verified catalog, reservation workspace UUID, exact derived final root and slot paths, actual root/slot inode identities, revision/sequence, manifest digest/file count and READY envelope hash. Validate count/digest against catalog and all reservations, uniqueness, expected live/slot tree set and exact independent file bytes/checksum/mode in both live+base. No extra children. Inventory is temporary recovery evidence, not separate history. Bounded streaming spool (row count/length/digest, actual allocation measured); no giant aggregate JSON.
2. **Durable closure:** validate actual anchors, flush files and dirs, fsync seal/parents. Maintain per-batch role checks and perform a concluding existing authenticated catalog query; binding and role must match initial capture. If catalog has advanced monotonically, retain verified latest observed watermark, keep exact selected pinned local result and report STALE/refresh-required rather than current READY; controller must not expose as completed current initialization until ordinary refresh succeeds. If denial/regression/network failure, do not publish, retain exact safe attempt status. No cross-request global remote HEAD or stronger concurrency/revocation guarantee than existing authority read contract.
3. Write PREPARED with inventory digest/length and anchors in short durable collection transaction. Re-open by anchored no-follow dirfds, recheck exact inode and occupancy. Move verified protected slots once, no-replace, from slots staging to Registry workspaces/<workspace-UUID>; fsync shared source and destination parents once after moving all (slot content already durable). Rename live subtree to target no-replace same mount; fsync source and target parents. During every gap, bootstrap row blocks child paths, claims RESERVED, no false REGISTERED; global Registry verify explicitly reports incomplete bootstrap instead of unexplained permanent stray slots. Recovery checks exact occurrence of each sealed inode in stage vs destination; unknown/dual/missing proof blocks.
4. **Final SQLite FULL transaction:** require active exact PREPARED attempt, unchanged plan/observed pointers, exact reserved member set/quota and seal. Precompute validated canonical registration rows and physical mapping outside write lock (bounded prepared/staging mapping; if SQLite TEMP use a pinned connection). One bulk transaction inserts exact root/slot/collection physical bindings and converts all RESERVED claims to REGISTERED with original workspace IDs and no double charge; check uniqueness, membership, expected row counts; publish READY or explicit STALE as above and set attempt PUBLISHED_CLEANUP. This commit is the Dot visibility boundary. No partial set visible to lookup. If commit uncertain, reopen/read exact terminal marker and rows first. Do not overwrite old state or destroy anything because response was lost. One writer transaction chosen initially for simpler correctness and far fewer commits; measure actual hold/BUSY/unrelated registration, don't silently replace correctness with faster streaming writes.
5. Retire exact proved private stage/inventory only, after no referenced published artifact remains there; cleanup marker is durable even across crash between delete and acknowledgement. Success requires final publication and exact result semantics; post-commit cleanup/ack loss verified on retry, not reinitialization. If view is STALE, normal update path handles fresh observation; no false current guarantee. Once READY, ordinary operations unchanged.

## 7. Failure, restart and collision matrix

| interruption | allowed | forbidden |
| --- | --- | --- |
| pre-catalog / partial wire response | discard known unsealed initial source, restart authorized capture (retain existing valid sealed watermark) | forget a verified newer catalog or accept partial response |
| BUILDING download, write, fsync, disk/limit or SIGKILL | no accepted children; exact owned restartable cleanup, hold quota until disposition, then retry build from zero; retain plan/observed | resume from arbitrary unverified data, publish READY child, modify existing repo |
| PREPARED before promotion | verify exact seal; complete collection-level publication or reset exact unpublished attempt | use unverified data or delete other root |
| PREPARED during slot moves | reconcile each expected inode stage vs destination; complete or remove only proved unreferenced owned slots | glob delete workspaces, reclaim foreign slots |
| root physically moved before DB commit | gated; fully validate sealed content and exact root, finalize or explicitly reset only proved unchanged unpublished artifact; any external modification/missing proof requires operator attention | automatically delete potentially edited or previous published target |
| final DB commit/response uncertain or cleanup failed | check durable READY/PUBLISHED_CLEANUP; finalize readback and only private cleanup | release published quota, delete accepted root/slot or redo as initial |
| quota/path/race/collision/denial | fail closed, precise typed status, unrelated scopes unaffected | overwrite, silently increase capacity/timeout, false success |

Cleanup exact ownership: derive from fixed attempt ID and recorded physical identities, walk only confined validated namespace with anchored no-follow operations. If an artifact is outside stage or lacks verified sealed ownership, cannot assume it is disposable. Keep monotonic observed catalog across failed attempts; release/re-reserve only safely disposed unpublished claims, no double charge/lost claim. Explicit cancellation of entire unfinished collection is separate and requires proof no READY/pending/foreign data. No deletion of history or existing legitimate work. No automatic retry loop. After a fault, fast clone can restart initial build; this is not per-member resumability.

## 8. Test and performance gates

### Safety and Foundation (before actual optimization scale)

- Empty/new repo, duplicate labels, exact independent pins/root/slot identity, bytes & mode, direct equivalent READY layout and registry v4 strict version/old data preserved rejection; real SSH/PG; ordinary single-Strand and existing collection checkout/status/update/commit (including approved commit/recovery) unchanged.
- Route selection only fresh or explicitly recovered fast-init, existing READY/dirty/pending/frozen or legacy partial states stay legacy. Direct child init/checkout/status/update/commit/freeze/locate refused during bootstrap, other repos remain usable. Collection status not fake READY.
- Wrong pin/sequence/manifest/content/authority/role, partial and corrupt batch, missing/extra child, swapped inode/symlink/hardlink, invalid path, cross mount, capacity/space, concurrent namespace conflict and quota competition, final auth change, catalog regression/newer observation. Exact byte/version oracle for every test child.
- Fault boundaries before reservation, partial build, before/after final fsync, after seal, PREPARED, mid-slot moves, after root rename before DB commit, commit uncertain, after committed before ack, interruption during cleanup. Real SIGKILL and SQLite/ext4 reopen, verify untouched unrelated/existing data, no false READY, exact restart or final readback. Physical power-cut guarantee not inferred from SIGKILL.
- Preserve ordinary short regressions; no formal scale or 3000-revision-longitudinal on Foundation. Short actual CLI clone/status/update/registry verify and per-child commit must work without any schema reinterpretation.

### Actual 1k and 10k matched workload

Use previous independently generated synthetic 1k/10k cases: same customer data/history distribution, actual SSH+PG, 4 CPU/8GiB original isolated TEST, fixed toolchain and image fingerprint; unchanged update and 1% changed/1% added. No concurrent unrelated measurement workload deliberately launched by us; log host-disk interference if observed. Record per phase wall/CPU, actual file/dir fsync counts/time, SQLite commits and hold/wait, endpoint bytes, connections, actual peak RSS, owned inode/disk/stage size and failure. No model calls. Preserve failed results; subsequent fixes separate runs, not cherry-pick.

| gate | proposed target | evidence |
| --- | --- | --- |
| 1k initial clone | <=20s | ~3x vs 60.5; existing fetch 11s leaves ~9s for all other work |
| 10k initial clone | <=200s | ~3x vs 607.8; scale slope, not a 120k result |
| local apply 1k / 10k | <=8s / <=80s | approx 84% reduction vs 48.5s/1k tagged baseline, aspirational |
| exact correctness/security/durability | 100% full pin/root/slot/byte oracle; zero false READY or unauthorized exposure | non-negotiable |
| unchanged and mixed updates | unchanged semantics, <=120% of paired original 10k wall (13.30s/26.87s targets) | not a reason to weaken existing update/recovery |
| resources | <=8GiB container gate; no unbounded whole-repo buffers; after successful publication owned allocated bytes/inodes <=120% original same workload | separately measure staging footprint and actual RSS peaks |
| writer contention | observe exact lock hold and independent registration wait; no lost claim or hidden error; bounded existing BUSY/retry behavior | long final transaction must be measured, not inferred safe |

20s/200s are target gates, not verified speed or promised SLA. If a safe direct initializer misses, report actual improvement and bottleneck, retain integrity and consider separately reviewed bounded pipeline/parallel optimization. No wider timeouts, protocol/model changes or lowered publication standards. Full 120k physical/200k metadata acceptance remains paused even if 1k/10k pass; require user release after code review.

## 9. Implementation boundary and review

Potential later code areas: collection coordinator fresh dispatch and guard, small dedicated fast-init staging/publication coordinator, existing pure generation/manifest/state encoders, Registry v4 attempt record and bulk registration, location/guard/verifier and explicit cleanup semantics, tagged E4 measurement and tests. Existing ordinary checkout/update/recovery coordinators and authority/remote DB/wire contracts remain unchanged. No second database, no git-like staging, no background global runtime. Minimize shared-function refactors. Review RFI-01..06, especially final publication ordering/visibility, initial-only retry and preserved watermark, exact safe cleanup, strict schema v4 and target performance gates. This design does not authorize coding or any new size test.
