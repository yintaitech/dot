# Bead · High-Level Design

Version: V0.2 — Targeted review candidate
Status: G-HLD OPEN; HD-07 confirmed by owner; scope change and R1–R3 targeted review pending. No implementation authorization.
Baseline: approved Definition V1.0 / SRS V0.7 at `e9922c02058adfc086f304a45b44e24c2a65e9f2`. This PR contains [SRS V0.8 scope-change candidate](../requirements/SRS.md) and [change record](scope-change.md); the former frozen baseline remains authoritative until explicit approval. HD-07 is confirmed; other review dispositions and revised scope await final G-HLD approval.

## 1. Goal and minimal architecture

One executable, one PostgreSQL database, one authoritative transaction mechanism. The same bead binary runs the client CLI and remote on-demand authority. No permanent Bead daemon; SSH daemon and PostgreSQL are existing infrastructure. A command can use one SSH session with a versioned bidirectional internal protocol on stdin/stdout, including asset streams; stderr is diagnostic. Authority process exits after request/session completes.

```text
Application / Agent / Human
         |
      bead CLI
      /      \
whole local   SSH restricted remote command
workspace             |
ordinary files     bead serve (same binary, on demand)
base + candidate      |
                   PostgreSQL
          assets / history / grants / outcomes
```

The workspace represents a complete Strand at one fixed Revision, not a sparse projection. Transfer only needed asset bytes. Agent edits ordinary files; trusted caller controls protected metadata, freezing and domain review. Strand is the smallest asset visibility and transaction scope. No partial workspaces, user-visible staging/index, add/rm commands, selective commits, asset-level grants, application backend browsing API, paging/cursors, auto-merge, stash, external object store, independent cache, HA cluster or companion product. Exact CLI history and authorized discovery remain. A local file working copy is not an authority. No external business rules or effects are managed by Bead.

## 2. HLD decisions

| Decision | V0.2 disposition | Design |
|---|---|---|
| HD-01 | Review accepted | Single logical authority, one modular executable; on-demand invocations share the database. |
| HD-02 | Review accepted | PostgreSQL only; all ordinary asset bytes and metadata in the same database transaction. |
| HD-03 | Review accepted | Per-Strand revision sequence, immutable version transitions, derived current state. |
| HD-04 | Review accepted | Asset-level reuse, opaque bytes and verified digest/length, scoped to Strand; no chunks/object store. |
| HD-05 | Revised; targeted review | Complete workspace, protected baseline manifest, frozen candidate binding and safe local state transitions (§4). |
| HD-06 | Revised; targeted review | Single database acceptance, durable request outcomes and workspace reconciliation (§5–6). |
| HD-07 | Owner confirmed | SSH only; same executable, remote restricted bead serve on demand, versioned stdin/stdout internal protocol; no daemon/HTTP/RPC alternative. |
| HD-08 | Revised; targeted review | Read-only result, authorized resolve, bounded local recovery and fail-closed disaster recovery (§6, §8). |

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

## 4. Complete workspace, candidate and update (F1 / review R2)

Protected metadata is controlled by Bead/trusted host outside Agent write scope: Repository/Strand, fixed base Revision, complete baseline manifest (normalized path, stable Asset ID, Asset Version, digest/length), completion marker, and necessary pending request/candidate record. No partial projection or selection field. All effective changes in the complete managed workspace are automatically included by default; no user-visible staging area, add/rm or selective commit. Reject path escape, collisions, unsupported special files, incomplete checkout, corrupt metadata, inaccessible file or ambiguous scan. An incomplete scan cannot infer deletion. An explicit complete empty Strand differs from an interrupted checkout. Agent sees ordinary files, not authority credentials.

The trusted caller freezes the complete candidate; bead diff computes actual added/modified/deleted assets against the baseline, with exact old identities/versions and content binding, no history advancement. Canonical frozen descriptor binds scope, base, complete manifest identity, ordered changes, paths, exact candidate bytes via verified digests, metadata/evidence and stable request association. Candidate metadata must be finalized before approval; commit submits the frozen package, not a fresh scan of mutable files. No selective commit, user-visible stage/index, add/rm, remote prepare or seventh core object. Authority checks actual changes against the authoritative base and bound candidate; mismatch, stale base or invalid input fails atomically. Exact encoding, hash and local durable write primitives in DD.

### Ignore rules (owner direction)

A root optional regular file .beadignore expresses rules for excluding unnecessary *untracked* files/directories from automatic asset discovery. Proposed initial semantics: the control file itself is a normal versioned asset (cannot ignore itself), so rules travel with the Strand and are reviewable. Use simple documented patterns; exact grammar/precedence in DD, no promise of all Git ignore syntax. Reserved protected Bead state is never an asset regardless of ignore patterns. Existing managed assets remain tracked even if a rule matches; ordinary modifications/deletions are still detected, including tracked descendants in ignored directories. Ignoring a new file never represents deletion; remove an existing asset through ordinary filesystem deletion, not a rule or rm command. An invalid rule or uncertain managed scan fails safely; ignore rules cannot mask a tracked-file read/scan error. An ignored local file must not be silently overwritten by checkout/update if a target managed path collides; refuse safely and preserve the file. Ignored untracked files alone do not make a workspace dirty. Bead computes the complete effective change set, including any changed ignore file; diff binds exact rule bytes and effective candidate, commit uses that frozen package, not mutable live rules. Later effective edits remain dirty relative to accepted base; ignored untracked edits do not affect the frozen candidate. No remote prepare or user-visible staging mechanism; internal protected frozen package is solely a correctness/recovery artifact.

### Workspace state and update

Serialize Bead mutating commands for the same workspace; trusted caller must quiesce editors during operations that change files or base metadata. No global workspace mutex across independent clients.

| State | update / checkout into existing workspace |
|---|---|
| Ready, clean complete workspace | Pin target Revision, fetch only needed asset bytes, verify complete result, publish new local baseline and files coherently. |
| Dirty or incomplete scan | Refuse update; preserve local changes and old baseline. |
| Pending commit or accepted-but-not-finalized | Refuse update/new commit; recover original request first. |
| Updating, interrupted or local finalization interrupted | Recover local journal/staged generation before allowing another mutating command. No silently mixed baseline. |

Use a protected local recovery record and staging/backup of touched files (or atomic workspace generation switch where supported); durable intent before mutations, verified target completion before baseline publication, and recovery to verified old state or completion of verified new state. Metadata is never advanced on an incomplete update. Preserve user data; if recovery cannot prove integrity, block mutations and report recovery required, retain available data. DD chooses minimal crash-safe filesystem primitive and tests interruption at each boundary. No stash/auto merge. Commands do not claim full success on partial publication.

When a commit is accepted, update the local base to the **exact accepted Revision and authoritative manifest**, not a later head or the current live directory. Existing unchanged candidate files already equal accepted bytes; do not overwrite live user files. Edits made after freeze (including new/deleted files) remain as dirty changes relative to the new accepted base. If a live file changed during local finalization, preserve it; do not mark it clean unless it actually matches. If the manifest cannot be reconstructed from verified accepted result and frozen input, retrieve exact authoritative data with current authorization; otherwise keep pending. A result accepted remotely but local publication failed is still accepted: report local recovery required, never resubmit as a fresh request. If another writer advanced the Strand meanwhile, the recovered base remains the original accepted Revision; subsequent update requires clean workspace and new current authorization.

## 5. Atomic acceptance and authorization

Proposed authoritative processing (single DB transaction for all durable effects):
1. authenticate transport, bind trusted principal and scope; parse a bounded request, verify candidate structure and payload before durable acceptance.
2. Serialize relevant Strand and authorization checks at the authoritative boundary. Lock order and granularity in DD; authorization revocation and terminal resolution must use compatible serialization so a revoked permission cannot pass a stale check. Independent Strands must not share a logical conflict baseline.
3. Check request identity/outcome first (after scope/disclosure authorization); same identity and exact input reuses original terminal result even after head advances. Mismatch does not modify original result. New request checks current grant, current baseline, actual candidate and content integrity. If new request invalid, distinguish terminal rejection vs retryable/unknown; no partial history. Terminal non-acceptance persists only through authorized decision.
4. Valid no net change: durable terminal NO_CHANGES/no new revision. Nonempty metadata without a real asset change has a distinct terminal non-acceptance (illustrative METADATA_ONLY); metadata accompanies real accepted change. Keep rejected results distinct from accepted transactions.
5. Write necessary content, asset versions/transitions, revision, transaction metadata, head and durable accepted outcome atomically. Commit DB before reporting success. Rollback means no partial formal history.
6. On loss of response, caller queries original stable request identity. Result disclosure checks current rights; a new request cannot bypass unresolved state in a way that violates the authority's isolation guarantees.

Content can be prepared before database transaction to avoid long locks; no staged bytes grant access or imply acceptance. All supported asset bytes reside inside PostgreSQL; do not introduce filesystem publication/DB reconciliation. Store content digest and length; exact digest match checked on upload/read and verification. Deduplication within a Strand only; never expose presence of inaccessible content. Use storage transaction constraints rather than manual distributed compensation. Independent Strand concurrency does not mean no shared resource contention. Exact row locking, request retention and transaction isolation levels belong in DD and tests.

## 6. Request terminal protocol and workspace recovery (review R1 / F2)

Stable scoped request ID generated before transport. Before sending any possibly accepting request, durably save ID, base, exact frozen candidate or recoverable bytes, input binding and pending marker in protected workspace state. Persist by crash-safe local publication; failed persistence means no send. Restart recognizes pending even if no response, timeout, or local process died. No new request ID to bypass unknown. Normal reads/status/history remain available subject to authorization; pending frozen package cannot be overwritten or discarded. Live user files may be inspected/edited but do not alter protected candidate; update/new commit blocked for this workspace until terminal reconciliation.

```text
READY (clean or dirty)
  -> durable pending intent -> SEND / PENDING
  -> accepted original outcome -> LOCAL FINALIZE -> READY at accepted base
  -> terminal not accepted -> preserve old base + candidate -> READY
  -> unknown / lost reply / restart -> PENDING -> result / authorized resolve
```

The authoritative durable outcomes are ACCEPTED (original Transaction, Revision, base, input association), terminal NOT_ACCEPTED (old ID never accepts), and UNKNOWN (not a terminal claim); no-change and metadata-only are distinct non-acceptance reasons. Result is read-only even for admin. Resolve requires explicit scoped permission, can reuse a manage grant, and serializes with late commit. If resolve wins before arrival, durable barrier prevents later acceptance; if commit wins, no undo. Query absent, denied, timeout or expired ID alone is not terminal. Retain accepted and non-accepted barriers initially, no TTL replay. An optional exact same-ID, same-input retransmission may only be designed if it preserves single terminal semantics; normal recovery uses result/resolve, never a new commit. No remote prepare.

Local result/resolve with current disclosure authorization confirms original outcome and input binding, then reconciles local state under workspace lock. An unauthorized or unavailable result cannot clear pending. Accepted result advances base to exact accepted revision (§4), not current head; local finalization journal persists until complete. Terminal non-acceptance leaves old base and user bytes intact, preserves frozen candidate for inspection/re-review, then clears pending atomically. If original submitter lost rights, independently authorized resolver/reconciler must obtain necessary result disclosure; otherwise retain pending. A remote query's read-only guarantee concerns authority; explicitly requested local reconciliation may update protected local metadata, not remote terminal state.

Isolation is local to affected workspace/request, not a remote lock that stalls all independent submitters. Each independent workspace/Strand may submit normally; same-Strand requests still race under authoritative baseline check; no accepted stale overwrite. Application owns any stricter customer/run serialization. If pending storage is lost/corrupt and original identity cannot be verified, fail closed for that workspace, do not invent a fresh outcome. DD defines local journal, outcome handling, CLI exits and restart tests.

## 7. Strand authorization and streaming output (review R3)

Smallest data grant scope is entire Strand (Repository administration/discovery is a parent scope). No per-asset ACL or hidden-path collision. Five capability families: Read (current state), History (historical state), Commit (asset changes), Manage (repository/Strand and grants), Resolve (explicitly scoped active resolution, may be granted via Manage). No automatic implication of one capability by another; effective result disclosure checked separately (own result or explicitly authorized scope per DD), not conferred by Resolve. Read needed for complete checkout; Commit alone does not disclose asset bytes. Discovery lists only authorized repositories/Strands; no asset-level partial listing. Cross-scope denial must not reveal protected existence.

Every remote command binds authenticated identity from server-side SSH configuration, not client-supplied identity. Forced command bead serve, no arbitrary shell, forwarding, PTY or untrusted command interpolation. Database credentials accessible to trusted server process only. Host identity verification and restricted keys/accounts; exact mapping in DD. Same executable, one authority, on-demand process exits on completion.

For checkout, show, log, diff and all potentially long data results, pin one authorized Revision or history upper bound at command start. Check effective grant before start and before **each bounded output batch**; HLD proposes a single maximum of 64 KiB encoded payload per batch (not performance target; author-selected safety bound, DD details framing). Split large file/record into chunks for transport only; no file-internal versioning. Check current/head eligibility and revocation from fresh committed authority state, not a stale long-lived snapshot; authorization check and admission of each batch ordered against revocation via compatible short-lived synchronization. Release synchronization before blocking network I/O; bound not-yet-admitted output and do not preauthorize an unbounded queue. No new batch admitted after effective revocation; previously admitted/in-flight/already delivered bytes cannot be recalled. If current-only permission and pinned Revision becomes historical, stop unless independently authorized History; do not switch head. Completion signal follows final authorization/consistency check; nonzero/incomplete outcome on interruption or revocation, no success marker. CLI stages checkout until complete and verified; stdout history/show may contain a partial prefix, never label complete. No pagination, cursor, continuation token or cross-request query session; restart a command under fresh authorization. Limit option is a bounded result, not a pagination promise. Commit/resolve authorization rechecked at effective acceptance/terminal boundary. Exact protocol, errors, batch framing and lock order in DD.

## 8. Minimal backup and recovery

| Case | Required behavior |
|---|---|
| Process or system restart | PostgreSQL transaction/WAL recovery; local pending journal reconciles original outcome; no partial accepted history. |
| Complete trustworthy recovery material | Fence old authority, restore consistent DB (content/history/grants/outcomes), reconcile all accepted results and current permissions to verified required recovery point, validate exact references and integrity, then authorize reopening. |
| Only old backup without proof of continuity | Offline inspection by authorized operator only; no normal service, no replay, no stale permissions or false continuity. |

Old DB alone cannot establish absence of newer accepts/revocations; use verified complete recovery logs and independently trusted recovery-boundary information when available. If absent, isolate whole authority initially, retain unknown/gap. No HA, auto failover, independent proof service, multi-region DR or numeric RPO/RTO mandate. Integrity verify content bytes/digest, version relationships, head/history and outcome coherence; ordinary immutable history does not promise arbitrary privileged-admin tamper resistance. DD defines practical fencing, backup/restore procedure and verification evidence.

## 9. CLI and deployment

13 illustrative public command families (no add/rm or staging command): init, strand, checkout, update, status, diff, commit, log, show, result, resolve, verify, admin. Internal restricted serve is not a public application command. No HTTP/RPC/MCP/SDK or daemon; no backend search/preview, cursors or partial checkout. log --limit N, show revision [path], diff revision-a revision-b and local diff are conceptual examples. CLI outputs versioned machine-readable results and exit status; stderr diagnostics separate. Support batch full-workspace operations, exact historical retrieval and file/stdout outputs. Same binary client/server; remote SSH starts restricted bead serve with versioned stdin/stdout exchange, then exits; remote DB credentials only. Local diff offline with protected complete baseline; all remote operations authenticated. Language, packaging, concrete command names, flags and internal protocol remain DD decisions.

## 10. Targeted review

HD-07 is confirmed, no alternative transport evaluation. Review HD-05/06/08 and R1–R3: durable pending state, exact accepted base/local edits preservation, interruption-safe update, bounded streaming authorization. Review SRS V0.8 scope-change candidate and deferred consumer implications; no backend integration readiness claim. The scope change does not override G-SRS V0.7 until approved. No need to reopen HD-01–04 or product model. See [G-HLD](G-HLD.md) and [scope change](scope-change.md). DD specifies exact persistence schema, locks, command protocol, local crash-safe publication, recovery procedure and deterministic tests. G-HLD OPEN, no coding, M0, paid experiment or deployment. Companion product and consumer detailed design deferred.
