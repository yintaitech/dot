# Bead · High-Level Design

Version: V0.1 — Review candidate
Status: HLD design started; no implementation authorization.
Baseline: [Definition V1.0](../../DEFINITION.md), [SRS V0.7](../requirements/SRS.md), [G-SRS approved](../reviews/G-SRS.md), frozen at `e9922c02058adfc086f304a45b44e24c2a65e9f2`.
Scope: generic versioned assets; no consumer-specific domain model. The HLD does not modify approved requirements. Decisions below are recommendations for G-HLD review, not finalized technology selections.

## 1. Goal and minimal architecture

Bead lets a trusted caller manage versioned assets like ordinary files without building its own version, history, atomic acceptance and recovery system. Reuse mature transactional storage; implement only the versioned-asset semantics it does not provide. Prefer one CLI, one authority, one durable database, and no required independently deployed object store, cache, queue, scheduler or second authority.

```text
Application / Agent (ordinary workspace files)
  trusted caller: freeze candidate / domain validation
          |
  bead CLI: checkout, local diff, commit, read/history, result/resolve
          |
  authenticated restricted transport (candidate: SSH)
          |
  bead authority: scope, authorization, version and integrity checks
          |
  single transactional database (candidate: PostgreSQL)
```

Local workspace and cache are reconstructible, not accepted history. Authority owns accepted versions, results, and Bead authorization. Application owns business semantics, evidence/approval, external state and its runtime logs. No general conditional transaction engine, cross-Strand atomic writes, auto merge, public SDK/API/MCP, hosted platform, large-file engine or companion-product dependency.

## 2. HLD decisions

| Decision | Recommendation | Why / alternative |
|---|---|---|
| HD-01 | Single logical authority, modular executable; CLI and restricted authority mode | Avoid microservices; local deployment and remote execution can share core logic. Multiple invocations are not multiple acceptance authorities. |
| HD-02 | PostgreSQL initial candidate, store ordinary asset bytes and metadata in the same DB transaction | Consistent atomic commit, locks, indexes, mature backup; avoid filesystem/DB dual write. SQLite single-host alternative if deployment/concurrency rationale changes; no mandatory second engine. |
| HD-03 | Per-Strand monotone revision sequence, immutable version/transition records, derived current head | Logical snapshots by version validity / indexed history, not full snapshot copies or global Git tree. |
| HD-04 | Asset-level content reuse, opaque bytes, scoped digest and byte verification | Content identity distinct from Asset identity. No file-type engine, chunking or separate object store initially. |
| HD-05 | Local workspace manifest + exact immutable candidate package/binding | Bead computes diff before submit; trusted caller freezes and validates; authority recomputes/checks exact accepted change set. No remote prepare or extra product object. |
| HD-06 | One database transaction for acceptance and result, scope-local serialization | Stale baseline conflict, independent Strand histories; authorization and terminal resolution checked at effective boundary. |
| HD-07 | Restricted authenticated SSH command/subsystem as initial remote candidate, machine-readable versioned messages | No arbitrary shell, DB credentials or public API for clients. Compare a small private RPC service only if required by deployment/security; not both by default. |
| HD-08 | Read-only result query and authorized resolution; fail-closed restoration | Durable request terminal facts; restore cannot reopen stale authority based on backup alone. |

## 3. Logical model and storage projection

The approved six concepts remain the only public product concepts.

| Concept | Logical representation candidate |
|---|---|
| Repository | Stable ID, isolation and administrative boundary |
| Strand | Stable ID, repository, current revision (explicit empty baseline), independent sequence |
| Asset | Stable ID and owning Strand; logical identity independent of path/bytes |
| Asset Version | Immutable version ID, asset, associated accepted revision, exact path and content reference, operation/status as needed |
| Revision | Stable ID and sequence in one Strand, immutable parent/base relationship and accepted transaction |
| Transaction | Stable accepted ID, Strand, baseline, resulting revision, exact change list and caller-provided metadata |

Internal tables/records are not additional public concepts: content bytes keyed within authorized reuse scope, path/current projection if justified, durable request outcome, grants, and schema/migration metadata. Prefer append-only accepted records; current projection may be rebuilt. One unique live path per Strand is a storage invariant, not a domain uniqueness engine. New asset identity is allocated for new creation; delete then recreate same path uses different identity. Initial rename is unsupported. A versioned asset change is represented once; unchanged assets retain their prior version. A tombstone or deletion transition preserves historical identity; no automatic purge. No full-copy revision tree. Initial historical view can use latest applicable transition per asset at requested revision with indexes; if optimization needed, add derived indexes/projections without changing semantics. Precise references include enough scope/identity to avoid rebinding old references. IDs independent of hashes and path, not reused after restore. Physical keys and SQL in DD.

## 4. Workspace and candidate lifecycle (F1)

The workspace contains ordinary user files and protected Bead metadata for selected scope, fixed baseline, materialized coverage, identity/version mapping and completeness. Metadata under trusted control, outside Agent write scope; no credentials exposed to the Agent. The trusted caller freezes candidate bytes and selection before review. CLI computes machine-readable actual additions/modifications/deletions, stable existing identities and old versions, exact new content or binding, fixed baseline, coverage, selected scope and completeness. Complete trusted workspace can infer deletion; partial view only explicit selected changes, missing files outside confirmed scope never mean deletion. Ambiguous scan, path escapes, invalid special files or incomplete baseline fail safely. No history created by checkout/diff.

Proposed binding: canonical candidate descriptor including repository/strand, baseline, coverage/selection, ordered change records, expected old identities/versions, normalized supported paths, exact new bytes via verified content digests, transaction metadata/evidence and stable request identity association. Encoding and hash algorithm in DD; hashes are content bindings, not access tokens or acceptance proof. A local immutable package or protected equivalent binds these exact inputs. Trusted host approves descriptor AND relevant bytes; metadata provided during review is frozen before final binding. Submission uses the approved package, never rescans mutable files silently. Authority checks scope, baseline, content integrity and recomputes actual candidate effect, comparing it to bound reviewed input. Changed input requires fresh diff and review; old binding rejects it. A successful commit yields accepted transaction and revision; new IDs/versions are formal only on acceptance. No remote prepare, reservation or second commit. The CLI may manage staging internally, but it does not create accepted versions.

## 5. Atomic acceptance and authorization

Proposed authoritative processing (single DB transaction for all durable effects):
1. authenticate transport, bind trusted principal and scope; parse a bounded request, verify candidate structure and payload before durable acceptance.
2. Serialize relevant Strand and authorization checks at the authoritative boundary. Lock order and granularity in DD; authorization revocation and terminal resolution must use compatible serialization so a revoked permission cannot pass a stale check. Independent Strands must not share a logical conflict baseline.
3. Check request identity/outcome first (after scope/disclosure authorization); same identity and exact input reuses original terminal result even after head advances. Mismatch does not modify original result. New request checks current grant, current baseline, actual candidate and content integrity. If new request invalid, distinguish terminal rejection vs retryable/unknown; no partial history. Terminal non-acceptance persists only through authorized decision.
4. Valid no net change: durable terminal no-acceptance/no new revision. Metadata-only no version advance; metadata accompanies real accepted change. Keep rejected results distinct from accepted transactions.
5. Write necessary content, asset versions/transitions, revision, transaction metadata, head and durable accepted outcome atomically. Commit DB before reporting success. Rollback means no partial formal history.
6. On loss of response, caller queries original stable request identity. Result disclosure checks current rights; a new request cannot bypass unresolved state in a way that violates the authority's isolation guarantees.

Content can be prepared before database transaction to avoid long locks; no staged bytes grant access or imply acceptance. Initially ordinary file bytes can reside inside DB; do not introduce filesystem publication/DB reconciliation. Store content digest and length; exact digest match checked on upload/read and verification. Deduplication within authorized scope only; never expose presence of inaccessible content. Use storage transaction constraints rather than manual distributed compensation. Independent Strand concurrency does not mean no shared resource contention. Exact row locking, request retention and transaction isolation levels belong in DD and tests.

## 6. Request terminal protocol (R1/F2)

Stable scoped request ID generated and retained before sending; bind canonical input. Outcome records distinguish ACCEPTED (original transaction/revision/base/input binding), terminal NOT_ACCEPTED (old ID cannot later accept), and UNKNOWN (not a terminal claim). These names illustrative. Query is read-only even for administrators. Active resolution requires separate explicit scoped permission, which can reuse an existing management grant; disclosure permission remains independent. Serialization ensures active resolution and late commit race to exactly one terminal state. If active resolution wins before arrival, durable barrier prevents later acceptance. If acceptance wins, resolution cannot undo it. Denied resolution does not change original request or imply rejection. Expiry or missing record never alone establishes terminal non-acceptance; initially keep durable accepted and rejected/barrier identities rather than premature compaction. Healthy authority can close never-arrived request with authorized resolution; unavailable or unproven authority stays unknown, affected unsafe progression blocked. HLD does not assume request IDs are authorization credentials. DD must define scope binding, idempotency input mismatch, reconciliation of revoked original submitters, and non-disclosing errors.

## 7. Read and authorization model

Keep simple scoped grants for current read, historical read, submit, manage and explicitly authorized active resolution (may be expressed by scoped manage grant). Effective authorization verified for list, read, history/diff, output continuation, result disclosure and writes. A current-only reader loses permission to pinned R1 once it is historical; stop rather than silently moving to R2. Stable pagination is bound to a pinned view, identity and scope; recheck permission every page/output boundary. Use bounded output and machine-readable incomplete/error distinction. Already released or unavoidable in-flight bytes cannot be recalled. Old references resolve original bytes or explicit unavailable, never replacement content. Caller-side caches are not authorization or storage authority; Bead-controlled cache delivery remains subject to effective checks. Revocation, submit and active resolution order enforced at effective authority boundary. No domain RBAC engine or external system credentials. SSH candidate must bind identity from trusted server configuration (not self-reported payload); forced command/subsystem, no shell/forwarding, bounded input, restricted service credentials, server identity verification. Local trusted admin uses equivalent scope checks or explicit audited operational role. DD specifies threat model and exact transport framing.

## 8. Backup, integrity and service reopening (R2)

One authoritative DB means content, history, outcomes and grants can be backed up consistently together. Ordinary process restart recovers committed state through mature DB durability. Distinguish offline restore verification from permission to reopen. For a controlled restore of known latest state, operator establishes old authority is stopped/fenced, accepted history/results and current grants correspond to the recovered authority, exact references remain stable, and integrity checks pass. For an older backup, recover missing durable history/outcomes/grant changes using verified recovery material (e.g., complete retained recovery logs) and independently trusted evidence of the required recovery boundary. A restored DB cannot prove by itself there were no newer accepts or revocations. If evidence is incomplete, do not reopen the affected scope; no guessing terminal outcomes, reissuing old IDs, granting stale permissions or rebinding references. No unconditional availability guarantee after unrecoverable loss. Operational recovery procedure and trust assumptions are HLD/DD decision points; initial conservative isolation may cover the whole authority. Do not add an external proof service merely to promise recovery from missing data. Integrity verification checks content bytes, reference relations, revision/change chain, head and accepted result consistency. Ordinary immutability is not arbitrary privileged-admin tamper resistance. Quantitative backup/restore time and capacity deferred.

## 9. Interface and deployment boundaries

Conceptual CLI families (names not frozen): init/manage; checkout/update; diff candidate; commit; list/read/history/diff revision; result; resolve; verify; admin recovery. Non-interactive, versioned machine output and exit status, diagnostics separate. Batch reads and change descriptors; no per-asset remote CLI loop required. Local diff may be offline for verified complete local inputs. Remote operations authenticate and perform effective authority checks, never arbitrary DB access. Support a single authority deployment initially; separate service mode or SSH on-demand processes are alternative execution hosts, not additional authorities. Credentials, grants and DB are managed on authority side. Implementation language and deployment package remain design decisions. Do not introduce public licensing or publication.

## 10. Feasibility and review scope

This candidate is not implementation evidence. Targeted design review should decide HD-01–08, specifically:
- Is single transactional DB sufficient for initial ordinary files and history? Is PostgreSQL the simplest fit under intended deployment?
- Can workspace identity/coverage and immutable candidate binding implement F1 without an extra remote acceptance stage?
- Do locks and request outcomes provide R1/F2 terminal uniqueness and current authorization ordering?
- Are offline recovery, fencing and verified reopening sufficiently explicit without duplicating infrastructure or assuming impossible recovery?
- Is restricted SSH an appropriate first transport, or is a minimal private service simpler for the deployment? Select one after review.
- Does historical query, identity, logical deletion and incremental storage preserve the complete approved contract?

Map all 40 SRS IDs to HLD sections in the review matrix; DD then defines exact schema, locking, CLI/transport, security, recovery and deterministic test fixtures. No numerical cost/performance threshold required at this gate. Correctness and safety remain test obligations. G-HLD is OPEN; no code, M0, paid experiments or consumer implementation authorized. The consumer storage detailed design and independent companion product remain deferred.
