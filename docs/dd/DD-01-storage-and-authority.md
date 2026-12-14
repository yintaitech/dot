# DD-01 · PostgreSQL storage and authority

Version: V0.1 — Review candidate
Baseline: `105a62bc2e11feb271cf003b96f63a6248c1d80e` · Definition V1.1 / SRS V0.9 / HLD V0.3; G-HLD PASSED.
Scope: implementable physical model and transaction semantics, not migration code or runtime evidence. DD-02 owns encoding/protocol, DD-03 local durability, DD-04 recovery deployment, DD-05 tests. The six product concepts are unchanged. Names below are internal relational names; clients see only CLI contracts.

## 1. Decisions and non-goals

| ID | Proposed detailed decision |
|---|---|
| D01-01 | PostgreSQL is sole accepted-state store; ordinary file bytes in bytea; no external object store or separate staging DB. |
| D01-02 | One physical revisions table also stores the one-to-one accepted Transaction. Distinct public IDs; genesis has no Transaction. |
| D01-03 | Immutable per-asset version transitions including deletion; stable asset path, no rename inference; query latest transition at fixed sequence. No stored full snapshot or mutable live-path projection initially. |
| D01-04 | One durable terminal row per full request key; missing row is UNKNOWN, not non-acceptance. Never-arrived barrier has no invented input binding. |
| D01-05 | READ COMMITTED with explicit repository then Strand row locks; repository shared for normal operations, Strand exclusive for commit/resolve/Strand grant changes, compatible shared authorization read. |
| D01-06 | Three roles; repository Admin is inherited by contained Strands, no reverse escalation; server identity stable, request ownership enforced. |
| D01-07 | Stable random UUID identity, SHA-256 exact-byte content digest, Strand-local reuse; monotonic sequence is ordering, not identity. |

No need for a Git object DAG, global sequence, event bus, database per customer, cross-Strand transaction, soft-history rewrite, trigger-based workflow or materialized full snapshots. Exact SQL migration follows implementation authorization. This document fixes proposed column types, keys and invariants sufficiently to review the schema.

## 2. Physical model

Use a dedicated PostgreSQL database/schema and restricted service role. All keys below include their parent scope; all composite foreign keys use the complete scope, never an unscoped ID/digest. UUID v4 random IDs (server-generated except Request ID), bigint sequence starting at 0, timestamptz UTC server observation time (not causal ordering), text UTF-8 with deterministic C collation for path keys, bytea SHA-256 32 bytes and opaque file bytes. No reuse of identity after restore; UUID collisions fail rather than alias.

10 application tables. For key definitions, scope abbreviates (repository_id, strand_id); optional composite references use nullable sequence/digest only in the permitted shapes, with non-null scope columns. Schema migration bookkeeping is internal tooling, not a product object.

| Table | Columns / primary key | Constraints and relations |
|---|---|---|
| principals | principal_id uuid PK; display_label text | Stable server-controlled ID; immutable identity, no physical deletion/reuse. SSH credential mapping is trusted configuration, not client assertion. |
| repositories | repository_id uuid PK; name text; created_at timestamptz | Name is label, not identity; initial creation by trusted host bootstrap (§5). |
| repository_admins | repository_id, principal_id PK | FK repository/principal. Presence = repository Admin; no lower repository grant in initial contract. |
| strands | repository_id, strand_id PK; name text; head_seq bigint; created_at | FK repository; head FK to revisions (scope,seq), deferrable initially deferred to allow genesis creation. |
| strand_grants | repository_id, strand_id, principal_id PK; role smallint | FK Strand/principal; role 1=Read,2=Write,3=Admin; no grant row = none. |
| revisions | repository_id, strand_id, seq PK; revision_id uuid; base_seq bigint nullable; transaction_id uuid nullable; owner_principal_id uuid nullable; request_id uuid nullable; metadata bytea nullable; accepted_at timestamptz | Unique scoped revision_id and transaction_id, unique accepted request key (scope,owner,request); FK Strand, parent revision and principal; genesis exception below. |
| assets | repository_id,strand_id,asset_id PK; path text; created_seq bigint | FK Strand and creation revision. Path immutable for identity; duplicate path across deleted generations allowed. |
| asset_versions | repository_id,strand_id,asset_id,seq PK; version_id uuid; kind smallint (1=content,2=deleted); digest bytea nullable | FK Asset, revision, and scoped content digest if content; unique scoped version_id; content required for kind=1, null for tombstone. |
| contents | repository_id,strand_id,digest PK; byte_length bigint; bytes bytea | FK Strand; 32-byte digest; nonnegative length equals byte length. SHA-256 verified by service on ingest/read/verify; verify stored bytes against digest/length before reuse; compare bytes exactly when a second payload is supplied, rejecting any mismatch. |
| request_results | repository_id,strand_id,owner_principal_id,request_id PK; outcome smallint; reason text; input_digest bytea nullable; base_seq bigint nullable; accepted_seq bigint nullable; decided_by uuid; decided_at timestamptz | FK Strand and both principals; optional FK base/accepted revision where known. ACCEPTED requires digest/base/accepted_seq; NOT_ACCEPTED requires accepted_seq null; null digest permitted only for never-arrived resolution. base_seq null permitted for terminal barrier or rejected unknown/stale/nonexistent base (store reported base identity within bound input, not false FK). |

Revisions: genesis seq=0, base/transaction/request/owner/metadata null, explicit unique revision_id. Other rows seq>0, base_seq=seq-1, transaction_id/owner/request required, metadata optional opaque bytes. Separate public Transaction ID and Revision ID are not conflated; one accepted transaction produces one revision. FK from revision accepted key to request_results, deferrable initially deferred; accepted result references its exact revision, with scoped key/seq consistency enforced by composite FK (add UNIQUE(scope,seq,owner,request) on revisions). For ACCEPTED verify result base_seq equals revision base_seq, accepted_seq=base_seq+1 and recorded input binding; enforce same-row checks plus final service assertion. One accepted result per accepted revision (unique scoped accepted_seq for non-null). A deferred FK by itself does not prove that the target request has ACCEPTED status; the service must assert status, exact key/base/seq and complete changes within the same locked transaction, and verify checks both directions. No transaction/revision for no-change, metadata-only or rejection. For valid bound NOT_ACCEPTED retain input_digest even if claimed base does not exist; base_seq nullable and base identity remains part of digest binding.

Required SQL-level constraints: NOT NULL on nonoptional fields; scope composite FKs; unique immutable public scoped IDs; checks on enum, digest length, seq and genesis/accepted shapes, byte length, outcome shape. Set ON DELETE RESTRICT/NO ACTION; no cascade history deletion. Service role has no UPDATE/DELETE on contents, assets, asset_versions, revisions, request_results; UPDATE only strands head and mutable grant rows as appropriate. Schema owner/migrator separate. Ordinary operations never rewrite accepted rows. Privileged database administrator tampering not guaranteed detectable; verify checks structural and byte integrity. Additional invariants needing more than a row check (head at max contiguous revision, single live path, matching creation transition, no resurrection, bijective accepted result) are enforced under locked commit and independently verified; no general trigger engine.

## 3. State, snapshots and references

For pinned revision sequence q, get the last version transition per asset with seq <= q, discard tombstones, join immutable asset path and scoped content digest. Example query shape (scope bound and authorized first):

```sql
WITH last_version AS (
  SELECT DISTINCT ON (asset_id)
    asset_id, seq, version_id, kind, digest
  FROM asset_versions
  WHERE repository_id = $1 AND strand_id = $2 AND seq <= $3
  ORDER BY asset_id, seq DESC
)
SELECT a.path, v.asset_id, v.version_id, v.digest, c.byte_length
FROM last_version v
JOIN assets a ON (a.repository_id,a.strand_id,a.asset_id)=($1,$2,v.asset_id)
JOIN contents c ON (c.repository_id,c.strand_id,c.digest)=($1,$2,v.digest)
WHERE v.kind=1
ORDER BY a.path COLLATE "C";
```

The join above is a logical query for valid storage; implementation must detect a missing required relation/digest rather than silently drop a row (e.g. left join plus fail-closed validation; normal FKs prevent it). Never return a partial manifest as complete. Use no giant read transaction holding grant locks over network. Accepted rows are immutable so repeated bounded local query work against the pinned seq does not drift when head moves. No cross-request pagination. Pin history upper bound for log; show by exact revision/path or scoped asset/version reference; compare two exact snapshots by path/identity/version and digest. Same path delete/recreate is a different Asset ID even if bytes match; diff reports identity transition (delete+add) across such revisions. Within one candidate existing path changed bytes is modify, removed path is delete, new path is add. A local delete/recreate before one commit with same existing path is interpreted by net effect, not intermediate filesystem events. No rename command/inference.

Creation adds assets + first content version; update adds version for existing live ID; deletion adds tombstone transition and retains old bytes; never resurrect a tombstoned asset. No changes for identical bytes at existing path. Exact refs carry repository, strand, object kind and stable ID; path is lookup in a specified revision, not a permanent identity. IDs are not access tokens. If reference not authorized, return generic unavailable/denied without existence oracle.

Index baseline: PK/unique indexes above; asset_versions(scope,asset_id,seq DESC) for latest per asset (PK can support the ordering by scan where possible; add only if needed); asset_versions(scope,seq,asset_id) for transaction changes; assets(scope,path) for path history; revisions(scope,seq) for log and pin; strand_grants(principal_id,repository_id,strand_id) and repository_admins(principal_id,repository_id) for discovery. No extra projection initially. Complete snapshot costs history scanning; measure later before adding derived projection. Enforce unique active paths by validating final candidate against locked current view; tombstone frees path only at acceptance. No uniqueness claim based on untrusted client manifest. Case/Unicode path and platform collision rules in DD-03; DB equality is exact canonical UTF-8 path, no case-folded identity. 

## 4. Acceptance and terminal outcome

Prepare bounded candidate bytes and validate framing, content lengths and digests before acquiring DB write locks. Temporary trusted process spool allowed only for transport preparation, isolated and disposable; no accepted state outside DB, no remote prepare/registration. Bind candidate descriptor to full scope, base Revision identity, complete baseline, ordered changes, old identities/versions, normalized paths, exact new content and metadata/evidence; DD-02 fixes canonical encoding, digest and transport. Recompute bound actual candidate against authoritative base, reject duplicate/ambiguous path changes, unsupported types, out-of-scope or missing bytes. If reuse digest exists in authorized Strand, verify stored content digest/length against the frozen descriptor. If bytes are supplied, verify and compare them exactly to any existing row; a mismatch is an integrity failure. Digest-only reuse relies on the SHA-256 binding to trusted locally frozen bytes, not on an unverified claim of byte equality or a cross-scope existence check. DD-02 defines negotiation within the same authenticated scope; SHA-256 is integrity/content identity, not Asset ID or permission. No hash-only access across Strand. Before acceptance compare actual bytes against descriptor; no silent rescan of mutable files.

Single transaction in READ COMMITTED (lock protocol §5):
1. Authenticate real SSH principal and check current Write/Admin in target scope. Derive full request key; authorize before outcome lookup. Server never accepts caller-supplied owner for commit.
2. Under locks, look up terminal row before current head validation. If known ACCEPTED or bound NOT_ACCEPTED and exact input matches, return original outcome; different input rejects without mutating record. If unbound NOT_ACCEPTED, any commit under key is permanently rejected regardless of bytes. Never create a second accepted revision. Read-only result and resolve are separate paths below.
3. New key: check exact current head Revision ID, full baseline/candidate, integrity and supported limits. On authorized deterministic rejection (e.g. stale base or valid no-op) persist terminal NOT_ACCEPTED with exact input binding if verified; no accepted changes. Malformed/unbound input, unauthorized or transient failure does not invent a terminal record. If authority cannot establish terminal, client treats outcome as UNKNOWN, not safe rejection. Valid current no-net change = NO_CHANGES; with nonempty metadata and no net change = METADATA_ONLY, distinct reason, no accepted history. Check auth/base before no-op. 
4. For real changes allocate seq=head+1 and stable IDs, insert required content rows, revision/transaction, new assets and version transitions; verify resulting active path uniqueness, complete effective change set and original bound input. Insert ACCEPTED result with original base and seq. Update head to seq (assert old head); all relations and terminal record commit atomically. Invariants and deferred FK checks pass before commit. No result returned as successful until durable commit. Do not reuse consumed seq after accepted commit; rolled-back allocations never become public.
5. On failure before DB commit roll back all durable effects. A lost/ambiguous commit acknowledgement is UNKNOWN unless independently authorized read confirms terminal. Query original key; never treat SQL/SSH failure as non-acceptance solely because of disconnect. DB commit success followed by response authorization loss still leaves accepted history; response may be denied, local pending preserved. Do not retry under fresh ID.

Outcome semantics:
| Operation | Conditions | Effect |
|---|---|---|
| result | current Write own key / scoped Admin target | read-only lookup; missing -> UNKNOWN; no insert/update |
| resolve | same role/ownership checked at effective boundary | if terminal return unchanged; if absent create permanent NOT_ACCEPTED with reason RESOLVED, null input/base, actor recorded; one atomic commit |
| commit | current Write own key | check existing result; otherwise accept atomically or establish bound terminal non-acceptance as above |

Resolve does not assert that a candidate ever arrived. Actor is actual resolver, owner remains original principal. Existing terminal record cannot be undone or edited. No TTL or cleanup of barriers in initial scope. Local pending reconciliation checks full key and accepted binding, or permanent unbound barrier (no candidate digest needed), as HLD. If bound result mismatch, keep pending. DD-03 owns local recovery algorithm.

## 5. Authorization, lock protocol and concurrency

Repository admin grant inherited as Admin for every contained Strand. Effective Strand role = max(repository Admin if present, direct Strand role or none). A Strand Admin only manages grants on that Strand; cannot create repositories, grant repository Admin or modify siblings. Repository Admin manages contained Strands and repository administrators. No asset-level ACL. Default deny. Bootstrap creates repository and first Admin in one trusted operator-only transaction, outside remote client role; no global fourth remotely configurable role. Initial principal registration/SSH mapping by trusted host operator, no client claims or ID reuse. DD-02/04 specify host controls. SSH credential removal does not alone retroactively revoke an already authenticated session; revoke effective Dot role to stop its subsequent admissions. If identity mapping no longer trustworthy, fence/terminate session or authority before reopening.

PostgreSQL READ COMMITTED: acquire locks in separate statements, then read fresh role/current state/outcome in a subsequent statement. Do not evaluate authorization from a stale pre-lock snapshot. Lock existing scope parent first then child; never upgrade a held shared lock or reverse order. Row locks held until transaction commit/rollback. Scope creation/administration uses repository exclusive lock before modifying its catalog. No routine physical deletion of Repository/Strand. Lock mode examples: SELECT ... FOR SHARE / FOR UPDATE on the corresponding row; lock only the scope row, not a join that unintentionally locks other rows.

| Operation | Repository lock | Strand lock | At effective boundary |
|---|---|---|---|
| commit / resolve | FOR SHARE | FOR UPDATE | role/ownership, outcome, base and effects; atomic durable commit |
| Strand grant change | FOR SHARE | FOR UPDATE | effective Admin; modify grant, commit |
| Repository Admin grant change / create Strand | FOR UPDATE | none (or FOR UPDATE for affected existing child, parent first) | effective repository Admin; modify catalog/grants, commit |
| result, fixed-view pin or data batch admission | FOR SHARE | FOR SHARE | fresh role (and ownership for request result), read exact immutable data; admit one batch |
| listing accessible Strand | FOR SHARE per repository and FOR SHARE per checked Strand, short transactions | same | recheck each disclosed item/batch; no unbounded multi-Strand locks |

Repository FOR SHARE is compatible among independent Strand operations; commit does not take a repo-exclusive lock or advance repo-global history. Repo grant changes take exclusive lock and serialize against all affected admission/acceptance, deliberately. Strand grant changes serialize with commits on same Strand. For result, role and terminal read in same short transaction, authorize output as below. No row for absent request is needed for locking: scope-exclusive lock serializes commit/resolve even before first arrival; unique PK secondary guard. On deadlock/lock timeout roll back, preserve pending unless authoritative terminal established; retries with original key only. Lock scopes never derive from client owner assertion.

For streaming pin revision/history bound first. Prepare at most next batch of immutable data without disclosing it; acquire locks, recheck effective role/ownership from current committed state, admit maximum 64 KiB encoded payload under locks. Release locks before blocking SSH output. One admitted batch per stream, no unbounded pre-authorized buffering; transport in-flight bytes cannot be recalled. No admission after effective committed revocation; newer head does not change Read authorization for pinned old data. Check completion marker under same policy, emit failure/incomplete not success if revoked or interrupted. DD-02 specifies framing/bounded records; no pagination. Read-only result never writes durable outcome. A downgrade Write->Read stops request result/resolve/commit, ordinary history continues. Recheck grants at actual acceptance/resolve even after upload. 

## 6. Integrity and recovery obligations

Use logged tables, fsync enabled, synchronous_commit on for accepted/terminal/grant transactions; no asynchronous acceptance or unlogged authority rows. PostgreSQL commit is durability boundary, not SSH response. DD-04 pins supported PostgreSQL version, backup configuration, recovery point evidence, authority fencing and reopen gate. Restore only offline unless proven full accepted history, terminal barriers and current grants to required boundary and old authority stopped/fenced. Old backup alone cannot prove absence of later accepts/revokes. No restore-by-overwrite, no automatic purge, no second authority.

verify checks exact byte digests/length, scope FK relationships, genesis and contiguous revisions/head, transaction↔request result bijection, accepted key/base/seq, no tombstone resurrection, path uniqueness at each transition, first version creation identity, immutable reference resolution, and no orphan accepted changes or contents missing. Structural verification cannot prove a privileged operator never removed a whole consistent suffix; DD-04 requires independent recovery-boundary evidence for reopening. Corrupt or unavailable required content is explicit error, not empty/alternative current bytes. Support limits (bytes per asset, transaction size/count, query resources) declared and enforced before acceptance, values in DD-05 based on chosen implementation; no mandatory performance target. PostgreSQL bytea practical size limit is not the advertised supported envelope.

## 7. Review cases and traceability

| Case | Expected authority outcome | SRS links |
|---|---|---|
| Genesis, concurrent first writes | Explicit seq=0; one same-base winner | M01,M04,T03,T06,W01 |
| A modified, B deleted, C new, D unchanged | one revision; A/C new versions; B tombstone; D unchanged; exact old snapshot | M02–M06,H02–H06,T02 |
| Delete then recreate same path | different identity, prior references unchanged | M02,M05,H03,I04 |
| Two independent Strands | both can advance, no shared version baseline | T06,T10 |
| Same ID same input after newer revision / changed input | original terminal / reject no mutation | T07,T08 |
| No-op, metadata-only, stale no-op | distinct nonacceptance; no history, base checked | T01,T03,T07 |
| Crash before send / late arrival / resolve race | UNKNOWN then unbound terminal or original accept; one terminal, no replay | T07,T08,W04,I02 |
| Fault before/during/after DB commit or response | old or new whole state; original outcome queried | T02,T08,I02 |
| Same Request ID two principals; revoke/downgrade | keys isolated; authorization follows lock order | A01–A03,T07,T08 |
| Fixed read R1 while head R2; revoke between batches | pinned R1 complete if authorized; else no new batch or false completion | H04,A02,A03 |
| Scope admin and cross-Strand attempt | no sibling management or existence leak | A01,A02,T10 |
| Digest reuse/corrupt content, old backup | scoped exact bytes, verify errors, no unsafe reopen | M06,I01,I03,I04 |

DD-01 covers authority-side contracts; W01–W04 local semantics, A04–A06 protocol, I03 deployment/reopen and N01–N04 complete engineering fixtures remain downstream. All cases design oracles, unexecuted. DD-05 will map all 39 Must individually; H07 remains deferred and T04/T05 retired.

## 8. Open details for subsequent volumes

Review D01-01–07, especially physical revision/transaction co-location, deriving snapshots without projection, exact FK shapes, repository/Strand lock order and terminal barrier. DD-02 chooses canonical descriptor, accepted-result envelope, authorized digest reuse, CLI status and protocol; DD-03 path/manifest and local journal; DD-04 backup/fencing/bootstrap and database version; DD-05 limits, language/build and tests. No formal implementation or production authorization. 
