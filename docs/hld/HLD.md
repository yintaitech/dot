# Dot · High-Level Design

> **2026-12-16 · Repo-Local-01 V0.3 (G-RL OPEN; V0.2 scope retained).** HD-05 local candidate: per-Repo .dot/SQLite/independent per-Strand base, known_head (exact anchor verified in new HEAD history), journal/freeze/locks; 0..N unique legal name=directory. Initial complete clone only, all private data durable then final fresh repo authorization immediately before rename and atomic durable READY under existing Repo lock; empty init; single directory Add exact terminal/release; later on-demand named Checkout and single Strand Update/Commit only. No global registry, durable Catalog copy, collection synchronization or fallback names. Local trusted editor; optional Harness isolation; authority unchanged. See [current candidate](../dd/Repo-Local-01.md). Prior contradictory local-layout/CLI text and old performance results are historical. No implementation or scale authorization.

Version: V0.5 — Repository authorization amendment candidate
Status: Owner confirmed two Repository roles on 2026-12-15, independent review pending. Prior G-HLD recovery and other decisions retained.
Baseline: Definition V1.1 / [SRS V0.9](../requirements/SRS.md) / [approved scope change](scope-change.md); predecessor Definition V1.0 / SRS V0.7 at `e9922c02058adfc086f304a45b44e24c2a65e9f2`. Reviewed HLD SHA `a6f4b1cfbc2eaf5027b8453dea9c485486a21997`; owner approved PR #3.

## 1. Goal and minimal architecture

One executable, one PostgreSQL database, one authoritative transaction mechanism. The same dot binary runs the client CLI and remote on-demand authority. No permanent Dot daemon; SSH daemon and PostgreSQL are existing infrastructure. A command can use one SSH session with a versioned bidirectional internal protocol on stdin/stdout, including asset streams; stderr is diagnostic. Authority process exits after request/session completes.

```text
Application / Agent / Human
         |
      dot CLI
      /      \
whole local   SSH restricted remote command
workspace             |
ordinary files     dot serve (same binary, on demand)
base + candidate      |
                   PostgreSQL
          assets / history / grants / outcomes
```

The workspace represents a complete Strand at one fixed Revision, not a sparse projection. Transfer only needed asset bytes. Agent edits ordinary files; trusted caller controls protected metadata, freezing and domain review. Strand remains the transaction, history and complete workspace scope; Repository is the authorization boundary, with Admin and Operator covering all contained Strands. No partial workspaces, user-visible file staging/index, file-level add/rm commands, selective commits, asset-level grants, application backend browsing API, paging/cursors, auto-merge, stash, external object store, independent cache, HA cluster or companion product. Exact CLI history and authorized discovery remain. A local file working copy is not an authority. No external business rules or effects are managed by Dot.

## 2. HLD decisions

| Decision | V0.3 disposition | Design |
|---|---|---|
| HD-01 | Review accepted | Single logical authority, one modular executable; on-demand invocations share the database. |
| HD-02 | Review accepted | PostgreSQL only; all ordinary asset bytes and metadata in the same database transaction. |
| HD-03 | Review accepted | Per-Strand revision sequence, immutable version transitions, derived current state. |
| HD-04 | Review accepted | Asset-level reuse, opaque bytes and verified digest/length, scoped to Strand; no chunks/object store. |
| HD-05 | Review accepted | Complete workspace, protected baseline manifest, frozen candidate binding and safe local state transitions (§4). |
| HD-06 | Review accepted | Single database acceptance, durable request outcomes and workspace reconciliation (§5–6). |
| HD-07 | Owner confirmed | SSH only; same executable, remote restricted dot serve on demand, versioned stdin/stdout internal protocol; no daemon/HTTP/RPC alternative. |
| HD-08 | Approved | Read-only result, authorized resolve, bounded local recovery and explicit continuous/controlled-loss recovery (§6, §8; limited revision candidate). |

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

Repository-local metadata is controlled by Dot and its trusted local caller; a Harness may independently isolate it from an Agent. It includes: Repository/Strand, fixed base Revision, complete baseline manifest (normalized path, stable Asset ID, Asset Version, digest/length), completion marker, and necessary pending request/candidate record. No partial projection or selection field. All effective changes in the complete managed workspace are automatically included by default; no user-visible file staging area, file-level add/rm or selective commit. Directory-level Add only creates/enrolls a Strand. Reject path escape, collisions, unsupported special files, incomplete checkout, corrupt metadata, inaccessible file or ambiguous scan. An incomplete scan cannot infer deletion. An explicit complete empty Strand differs from an interrupted checkout. Agent sees ordinary files, not authority credentials.

The trusted caller freezes the complete candidate; dot diff computes actual added/modified/deleted assets against the baseline, with exact old identities/versions and content binding, no history advancement. Canonical frozen descriptor binds scope, base, complete manifest identity, ordered changes, paths, exact candidate bytes via verified digests, metadata/evidence and stable request association. Candidate metadata must be finalized before approval; commit submits the frozen package, not a fresh scan of mutable files. No selective commit, user-visible stage/index, add/rm, remote prepare or seventh core object. Authority checks actual changes against the authoritative base and bound candidate; mismatch, stale base or invalid input fails atomically. Exact encoding, hash and local durable write primitives in DD.

### Ignore rules (owner direction)

A root optional regular file .dotignore expresses rules for excluding unnecessary *untracked* files/directories from automatic asset discovery. Proposed initial semantics: the control file itself is a normal versioned asset (cannot ignore itself), so rules travel with the Strand and are reviewable. Use simple documented patterns; exact grammar/precedence in DD, no promise of all Git ignore syntax. Reserved protected Dot state is never an asset regardless of ignore patterns. Existing managed assets remain tracked even if a rule matches; ordinary modifications/deletions are still detected, including tracked descendants in ignored directories. Ignoring a new file never represents deletion; remove an existing asset through ordinary filesystem deletion, not a rule or rm command. An invalid rule or uncertain managed scan fails safely; ignore rules cannot mask a tracked-file read/scan error. An ignored local file must not be silently overwritten by checkout/update if a target managed path collides; refuse safely and preserve the file. Ignored untracked files alone do not make a workspace dirty. When effective ignore rules change (including deletion of .dotignore), compare old baseline rules with new rules for existing untracked paths; status/diff and commit pre-send diagnostics explicitly identify paths newly included solely by the rule change, with machine-readable paths and a warning. Include these paths in the full effective frozen candidate; no add, selective commit or mandatory interactive prompt. A commit without prior diff still reports this expansion before sending; trusted review must bind the expanded candidate. Changes after freezing cannot enter the old binding. Dot computes the complete effective change set, including any changed ignore file; diff binds exact rule bytes and effective candidate, commit uses that frozen package, not mutable live rules. Later effective edits remain dirty relative to accepted base; ignored untracked edits do not affect the frozen candidate. No remote prepare or user-visible staging mechanism; internal protected frozen package is solely a correctness/recovery artifact.

### Workspace state and update

Serialize Dot mutating commands for the same workspace; trusted caller must quiesce editors during operations that change files or base metadata. No global workspace mutex across independent clients.

| State | update / checkout into existing workspace |
|---|---|
| Ready, clean complete workspace | Pin target Revision, fetch only needed asset bytes, verify complete result, publish new local baseline and files coherently. |
| Dirty or incomplete scan | Refuse update; preserve local changes and old baseline. |
| Pending commit or accepted-but-not-finalized | Refuse update/new commit; recover original request first. |
| Updating, interrupted or local finalization interrupted | Recover local journal/staged generation before allowing another mutating command. No silently mixed baseline. |

Use a protected local recovery record and staging/backup of touched files (or atomic workspace generation switch where supported); durable intent before mutations, verified target completion before baseline publication, and recovery to verified old state or completion of verified new state. Metadata is never advanced on an incomplete update. Preserve user data; if recovery cannot prove integrity, block mutations and report recovery required, retain available data. DD chooses minimal crash-safe filesystem primitive and tests interruption at each boundary. No stash/auto merge. Commands do not claim full success on partial publication.

When a commit is accepted, update the local base to the **exact accepted Revision and authoritative manifest**, not a later head or the current live directory. Existing unchanged candidate files already equal accepted bytes; do not overwrite live user files. Edits made after freeze (including new/deleted files) remain as dirty changes relative to the new accepted base. If a live file changed during local finalization, preserve it; do not mark it clean unless it actually matches. If the manifest cannot be reconstructed from verified accepted result and frozen input, retrieve exact authoritative data with current Read and appropriate result authorization; otherwise keep pending. A result accepted remotely but local publication failed is still accepted: report local recovery required, never resubmit as a fresh request. If another writer advanced the Strand meanwhile, the recovered base remains the original accepted Revision; subsequent update requires clean workspace and new current authorization.

## 5. Atomic acceptance and authorization

Proposed authoritative processing (single DB transaction for all durable effects):
1. authenticate transport, bind trusted principal and scope; parse a bounded request, verify candidate structure and payload before durable acceptance.
2. Serialize relevant Strand and authorization checks at the authoritative boundary. Lock order and granularity in DD; authorization revocation and terminal resolution must use compatible serialization so a revoked permission cannot pass a stale check. Independent Strands must not share a logical conflict baseline.
3. Check complete scoped request identity/outcome first (after current Repository Operator/Admin and owner-scope authorization); same identity and exact bound input reuses original terminal result even after head advances. A no-input terminal barrier always prevents acceptance, regardless of supplied content. A different input where a binding exists is rejected without modifying original result. New request checks current grant, current baseline, actual candidate and content integrity. If new request invalid, distinguish terminal rejection vs retryable/unknown; no partial history. Terminal non-acceptance persists only through authorized decision.
4. Valid no net change: durable terminal NO_CHANGES/no new revision. Nonempty metadata without a real asset change has a distinct terminal non-acceptance (illustrative METADATA_ONLY); metadata accompanies real accepted change. Keep rejected results distinct from accepted transactions.
5. Write necessary content, asset versions/transitions, revision, transaction metadata, head and durable accepted outcome atomically. Commit DB before reporting success. Rollback means no partial formal history.
6. On loss of response, caller queries original stable request identity. Result checks current role and request ownership; a new request cannot bypass unresolved state in a way that violates the authority's isolation guarantees.

Content can be prepared before database transaction to avoid long locks; no staged bytes grant access or imply acceptance. All supported asset bytes reside inside PostgreSQL; do not introduce filesystem publication/DB reconciliation. Store content digest and length; exact digest match checked on upload/read and verification. Deduplication within a Strand only; never expose presence of inaccessible content. Use storage transaction constraints rather than manual distributed compensation. Independent Strand concurrency does not mean no shared resource contention. Exact row locking, request retention and transaction isolation levels belong in DD and tests.

## 6. Request identity, terminal protocol and workspace recovery (F3-01 / F2)

The full request key is (Repository ID, Strand ID, Principal ID, Request ID). Principal ID is a stable server identity from trusted SSH mapping, never chosen by a commit caller; keys are not bearer credentials. Before any potentially accepting send, the CLI durably records the full verified key, base, frozen candidate or recoverable bytes, input binding and pending marker. Obtain/confirm the principal via trusted server identity mapping (e.g. read-only authenticated session identity response) before recording and sending; no remote request registration or prepare transaction. A changed SSH principal cannot silently reinterpret pending as its own. Admin may explicitly target the original principal for result/resolve; server authorizes the actual caller separately. Never recycle principal IDs. If local durable write fails, do not send. Crash before send still leaves a pending key. Normal status/file/history reads remain available under current permissions; update/new commit and discarding pending candidate are blocked locally until reconciliation.

```text
READY -> persist full key + candidate -> PENDING -> send
PENDING -> result / resolve original key
  ACCEPTED     -> verify key and input -> finalize exact accepted base -> READY
  NOT_ACCEPTED -> verify key and terminal barrier -> retain candidate/old base -> READY
  UNKNOWN      -> remain PENDING
```

Authority distinguishes ACCEPTED (original Transaction, Revision, base and exact input association), irreversible NOT_ACCEPTED (full key permanently barred; reason, input binding if already known), and UNKNOWN (not a terminal claim). NO_CHANGES and METADATA_ONLY remain distinct terminal non-acceptance reasons. For an authorized resolve of a key never received, atomically create a durable **unbound terminal barrier** for that key. This barrier proves the key can never accept; it does not purport to know the candidate, and needs no candidate payload/digest from the client. If an input binding is already recorded, retain it; do not replace existing outcomes or invent one. Delayed commit under that key must reject even if no input binding exists. Concurrent resolve and acceptance serialize on the same key/Strand: exactly one terminal result; accepted history cannot be undone. Unknown, missing record, timeout, denial or expired identity alone never establishes non-acceptance. Keep barriers and terminal outcomes durable across restart/verified restore, no TTL replay. Query result is strictly read-only at authority even for Admin. No remote prepare.

Current effective Repository Operator allows result/resolve **own** keys only; Repository Admin can explicitly target another principal’s exact key in that Repository. No grant cannot result or resolve. Request owner is server-bound, not a client claim; another Operator using the same Request ID has a different full key, cannot query or cancel the original. Current role and ownership checked at effective resolution boundary and before disclosure; downgrade/revoke denies as appropriate. Unauthorized attempt never changes terminal state and cannot expose existence. Resolution must not be treated as administrative override of accepted history.

Local reconciliation under workspace lock verifies the original full key and authoritative terminal result. ACCEPTED additionally requires exact recorded input binding and original accepted base/revision association, then recovers the exact accepted manifest (§4), not current head; retain pending journal until durable local finalization. NOT_ACCEPTED requires verified irreversible terminal for that full key, with no required candidate binding for a never-arrived barrier; if a binding exists, verify consistency or keep pending on mismatch. Keep old base, live bytes and frozen candidate for inspection/re-review, then clear pending atomically. UNKNOWN or unavailable, denied, mismatched or untrusted result leaves pending. Operator includes historical reads so a still-authorized operator can fetch accepted R2 even after R3. If revoked, Repository Admin may recover on original principal's behalf; trusted authorized reconciliation of local workspace is required, otherwise keep pending. Read-only result guarantee concerns the authority; explicit local reconciliation may update protected local metadata. No fresh request to bypass pending. Isolation is local to workspace/request; other clients may commit independently subject to baseline checks. DD defines journal, exact protocol, lock ordering and fault tests.

## 7. Repository authorization and streaming output (owner amendment)

Two Repository roles only: Admin includes Operator. Every existing and future Strand in the same Repository is covered; no Strand or asset ACL. Current and historical contents (including logically deleted assets) use the same authorization. No access by default. No cross-Repository authorization inheritance, no new Repository-global transaction or revision.

| Operation | Operator | Admin |
|---|---|---|
| Discover all Strands in Repository; checkout/update; current/history; log/show/diff; verify | yes | yes |
| Create Strand; commit | yes | yes |
| Result/resolve own request | yes | yes |
| Result/resolve another principal's request | no | yes, explicitly target exact owner/scope |
| Manage Repository authorization | no | yes, except own downgrade/revoke |

Remote Admin cannot downgrade or revoke its own grant, even with multiple Admins. Transfer by appointing another Admin first, then let that principal perform the change. Deny before mutation; trusted offline recovery may still clear grants.

Every remote command binds authenticated principal from server-side SSH mapping, not client-supplied identity. Forced command dot serve, no arbitrary shell, forwarding, PTY or untrusted command interpolation. Database credentials accessible to server only; verify host identity. For result/resolve, effective role and request ownership follow §6; disclosure and mutation remain distinct operations, not separately configured permissions.

For checkout, show, log, diff and long data results, pin a Revision or history upper bound at start and validate current Repository Operator/Admin; check again before each bounded output batch, **maximum 64 KiB encoded payload** per batch as accepted in review. Split large files/records for transport only. A newer head never changes the pinned view or required role. Evaluate role from fresh committed authority state, order check/admission against revocation via compatible short-lived synchronization, release before blocking I/O; do not preauthorize unbounded output. After effective loss of Repository grant, no new batch admitted; already admitted/in-flight bytes cannot be recalled. If a result stream contains request outcomes, recheck applicable role/ownership too; downgrade from Admin to Operator cannot authorize another owner’s outcomes, but own-key recovery remains authorized. Completion signal requires final authorization/consistency check; interrupted/denied output never reports complete success, checkout publishes only verified complete state. No pagination, cursor or cross-request session. Commit, resolve and grant changes recheck effective role/scope at their authority boundary; revoking the Repository role prevents all remote operations; Admin-to-Operator prevents ACL administration and another owner’s recovery while ordinary operations remain authorized. No independent current-to-history permission switch. DD defines framing, scope checks and lock order.

## 8. Minimal backup and recovery

| Case | Required behavior |
|---|---|
| Process or system restart | PostgreSQL transaction/WAL recovery; local pending journal reconciles original outcome; no partial accepted history. |
| Complete trustworthy recovery material | Fence old authority, restore consistent DB (content/history/grants/outcomes), reconcile all accepted results and current permissions to verified required recovery point, validate exact references and integrity, then authorize reopening. |
| Only old backup without proof of continuity | No service as original authority. Explicitly approved controlled-loss restart after effective old-lineage fencing, consistent restore/verify, current authorization rebuild and durable gap decision; fresh logical authority UUID/activation/host key, new workspace and references; original unknown/pending retained, no old replay or false continuity. |

Old DB alone cannot establish absence of newer accepts/revocations. For planned same-lineage recovery use credible fenced source/backup evidence and existing complete verify/comparison; no custom independent proof service. If insufficient, isolate old authority, retain unknown/gap and allow only approved new lineage as above. Alibaba Cloud RDS ordinary managed primary/standby failover/restart is trusted at logical instance level; no Dot HA coordinator or physical-node pin, no requirement for synchronous standby or numeric RPO/RTO. Known/suspected rollback requires controlled recovery; no zero-loss guarantee for undetected provider disaster. Integrity verify content bytes/digest, version relationships, head/history and outcome coherence; ordinary immutable history does not promise arbitrary privileged-admin tamper resistance. DD defines practical fencing, backup/restore procedure and verification evidence.

## 9. CLI and deployment

The executable name is `dot`; remote forced command is the explicitly configured Dot binary in `serve` mode (not an ambiguous PATH lookup). `.dotignore` is the ignore file. The Repo-Local-01 candidate places internal metadata in the Repository root `.dot/`; its name is not a security boundary. Client trust remains independent; optional Harness isolation is separate. Deployment must avoid Graphviz's same-named executable (see [naming decision](../NAME.md)).

Candidate CLI: clone/init repository (including zero Strands); add single directory; strand list authorized discovery; checkout by exact name; update/status/diff/freeze/commit/log/show/result/resolve/verify single target (root status local overview); admin. Repo root without target update/commit rejected. No whole-Repo Update or background discovery/sync. No file staging command. Internal restricted serve is not a public application command. No HTTP/RPC/MCP/SDK or daemon; no backend search/preview, cursors or partial checkout. log --limit N, show revision [path], diff revision-a revision-b and local diff are conceptual examples. CLI outputs versioned machine-readable results and exit status; stderr diagnostics separate. Support batch full-workspace operations, exact historical retrieval and file/stdout outputs. Same binary client/server; remote SSH starts restricted dot serve with versioned stdin/stdout exchange, then exits; remote DB credentials only. Local diff offline with protected complete baseline; all remote operations authenticated. Language, packaging, concrete command names, flags and internal protocol remain DD decisions.

## 10. Historical targeted review and approval

HD-01–07 accepted by fourth-round review (HD-07 owner-confirmed). Final targeted review only: HD-08/F3-01 never-arrived terminal barrier and principal-bound keys, three-role synchronization, and non-blocking ignore-rule expansion warning. F3-02 closed by Read including history; 64 KiB streaming accepted. Preserve R1–R3 guarantees; no renewed architecture/transport review. Review SRS V0.9 scope-change candidate and deferred consumer implications; no backend integration readiness claim. The scope change does not override G-SRS V0.7 until approved. No need to reopen accepted HD-01–07 or product model. See [G-HLD](G-HLD.md) and [scope change](scope-change.md). DD specifies exact persistence schema, locks, command protocol, local crash-safe publication, recovery procedure and deterministic tests. G-HLD PASSED by owner; no coding, M0, paid experiment or deployment. Companion product and consumer detailed design deferred.

Owner approval on 2026-12-14 supersedes all earlier review-pending statements. HD-01–08, three roles, F3-01/F3-02, ignore expansion and 64 KiB stream boundary accepted as design. DD details remain open, no engineering validation. Product/CLI rename is a separate subsequent change.

## Limited recovery-policy amendment (V0.4 candidate)

Same four-part request key within each logical authority namespace. Original binding remains immutable; different authority UUID is not succession and cannot reinterpret old key, workspace or reference; surviving restored UUIDs/rows are data within new lineage, not old terminal evidence. New work requires fresh trusted selection/new workspace/new request. Business may retire its old baseline gate by explicit recovery decision without setting original terminal, after current auth and external effects reconciliation. Normal pending gate, exact accepted Revision and DD-01 acceptance unaffected. Prior HLD V0.3 remains frozen until joint approval; no implementation authorized.


## Joint limited recovery-policy approval (2026-12-14)

Owner confirmed joint re-review passed and authorized freezing Dot PR #9 reviewed technical head `c4f7efa778115d3432c6e5e8a05cbf15bd324f3c` and Business PR #24 reviewed technical head `4335c9dea55837650b03c094ca56889d42e9b557`. Definition V1.2, SRS V0.10, HLD V0.4 and DD-01 V0.4 / DD-02 V0.5 / DD-03 V0.4 / DD-04 V0.2 approved as a single limited recovery-policy baseline. R01–R07 and P1-01/P2-01 closed at design level. P2-02 long-history measurements carried to DD-05, not executed. Earlier candidate/pending and previous-version status notes are historical; this decision controls current status. Normal acceptance, roles, exact input binding and history commitments unchanged except reviewed limited recovery policy. DD-05 next; G-DD OPEN. No implementation, paid testing, cloud provisioning, production or consumer DD authorization.

2026-12-15: [repository-only authorization amendment](../dd/Repository-roles-amendment.md) supersedes prior three-role and partial recovery policy.
