# DD-05 · Deterministic acceptance and PoC implementation plan

Version: V0.1 — Review candidate (2026-12-14)
Approved Dot baseline: `c00d37d459d5f2ee031671411427b1f8c75c2a70` — Definition V1.2 / SRS V0.10 / HLD V0.4 / DD-01 V0.4 / DD-02 V0.5 / DD-03 V0.4 / DD-04 V0.2. Joint Business baseline: `76b0b1151305c3cf28680949c19a815a230c6a40` — Joint Commit V0.4 / AS-01–03 V0.6; consumer implementation deferred.
Scope: select minimal engineering stack, supported envelope, independent fixtures/oracles, coverage and delivery gates. 39 Must, H07 deferred, T04/T05 retired. G-DD OPEN. No coding, paid testing, cloud provisioning, consumer DD or production authorization. Numerical support limits are proposed engineering boundaries, not latency/ROI/SLA targets. All cases unexecuted; golden hashes below are independently calculated fixture constants, not Dot implementation results.

## 1. Decisions

| ID | Candidate |
|---|---|
| D05-01 | One Go binary, PostgreSQL 17, OpenSSH forced command, supported Linux/ext4 filesystem; minimal dependencies and version-pinned reproducible builds. |
| D05-02 | Explicit initial ordinary-file and resource envelope; fail safely above bounds, never truncate or discard history/outcomes. |
| D05-03 | Independent deterministic state oracle, cross-language encoding fixtures, all 39 Must mapped to positive/negative tests. |
| D05-04 | Three generic synthetic scenarios plus one end-to-end long-lived Phoenix Business-style synthetic customer; domain logic stays in test caller. |
| D05-05 | Deterministic concurrency/fault/corruption/authorization tests on local PostgreSQL and targeted real RDS verification; disaster joint acceptance remains consumer responsibility. |
| D05-06 | Measure long-history cost at 100/1,000/10,000 Revisions, no optimization or numerical performance gate before evidence. |
| D05-07 | Sequential core-first implementation slices, evidence and independent review gates, no automatic authority to code, provision or deploy. |

## 2. Implementation and environment choice (D05-01)

Recommend Go 1.26 series (pin supported patch, compiler/image SHA and dependencies before first authorized implementation build; no claim this is latest), pgx/v5 PostgreSQL driver with explicit transactions and no implicit replay, golang.org/x/sys/unix for anchored local filesystem operations, standard library SHA-256, strict UTF-8, JSON, binary encoders, crypto/rand UUIDv4. Use small explicit CLI parser or audited minimal dependency; no ORM, web framework, Agent SDK, ORM migrations at startup, application history library, extra daemon. OpenSSH executable for client transport (no shell interpolation, exact trusted argv/profile), existing sshd forced command; one Go executable serves CLI and restricted remote entry. Parameterized SQL and ordered versioned SQL migrations embedded/installed by operator, not automatic application mutation. Pin Unicode White_Space property to Unicode 15.1 explicit table for Message validation; preserve exact UTF-8, no locale/normalization. Reproducible build inputs, Go module lock/checksum, explicit version/protocol, artifact checksum; no production credentials in build/tests. Candidate module packages: cli, wire, workspace, binding, store, verify, authority; internal names not domain objects. No public SDK.

Initial supported test platform Linux amd64, Ubuntu 24.04 LTS kernel 6.8+ with local ext4, case-sensitive, same filesystem workspace/state/stage, verified fsync/file+directory/rename/flock/openat2. Use actual pinned kernel/filesystem/mount options; reject unsupported semantics. Authority Linux same family, private RDS PG17 supported minor, TLS verify-full, OpenSSH supported distro package. Developer/CI local PostgreSQL 17 ephemeral container or isolated database (not production), exact matching schema/roles, normal SQL transactions. Filesystem crash tests must run on real local filesystem/VM or block-device fault harness, not assume container kill equals power loss. RDS-specific tests later on isolated authorized RDS with actual edition/kernel/config; use ordinary logical endpoint, HA recommended; do not require synchronous standby, physical-node checks or automatic failover controller. Record exact build, server_version, effective settings, OS/kernel/FS, SSH/driver versions, CPU/RAM/disk, instance/region class (sanitized), test seed and git SHAs. A new dependency/unsupported host/version requires review or equivalent evidence, not silently weakening guarantees.

Independent test harness Python 3.12 standard library (hashlib, struct, uuid, subprocess, fixture JSON) and POSIX shell; separate from Go encoder and state projector. At least Python and Go/second independent language caller plus ordinary shell exercise actual CLI with exact argv and JSON/JSONL; caller never imports Dot internals or queries DB on normal path. Test-only SQL observer and corruption tools use separate authorized roles and disposable fixtures; not product interfaces.

## 3. Initial supported envelope (D05-02)

Proposed bounded profile L1, subject to review and measurement. MiB = 2^20 bytes; all byte limits exact, decimal sequence limits within signed bigint. Enforce both authority and client wherever observable; limits cannot weaken exact verification or permissions.

| Item | Initial limit / rule |
|---|---|
| Ordinary file bytes | 16 MiB per asset; empty valid; binary exact; no special files, symlink, hardlink, mount crossing. |
| Canonical path | 1,024 UTF-8 bytes, each component ≤255 bytes, depth ≤32; no normalization; root .dotignore rule only absent/legal regular file. |
| Root .dotignore | 64 KiB, ≤1,024 rules, grammar DD-03; invalid fails complete scan. |
| Current complete live manifest | ≤10,000 live assets, sum logical live bytes ≤256 MiB; count includes rule file; full checkout required. |
| Effective transaction | ≤1,000 actual changes, ≤64 MiB new/modified logical bytes (deletions count as changes); limits apply to exact full set, no splitting. |
| Metadata argv | Message ≤4 KiB UTF-8, Context ≤32 KiB UTF-8, exact absent/empty distinction; test actual execve environment/argv; NUL invalid, no file/stdin alternative. |
| Workspace scan | ≤100,000 visited entries including required ignored branches; required complete scan/ignore expansion E/W ≤10,000 paths and ≤16 MiB serialized safety record. No truncation/age eviction. |
| Structural history prefix | ≤100,000 accepted non-genesis Revisions and ≤1,000,000 transition records per Strand; before accepting new changes ensure resulting prefix still supported. All 10,000-Revision benchmarks inside limit. No limit on history by age, no pruning; at envelope boundary old history remains available and valid result/resolve/reads do not require a new Revision. Expanding limits requires evidence, not a new version scheme. |
| Wire | ≤65,536 encoded payload bytes per frame/admission; exact framing DD-02; single logical control object ≤1 MiB, larger manifests/descriptors streamed using DD-02 byte-stream contract, bounded parsing. |
| Machine output | JSON aggregate ≤32 MiB; JSONL/raw stream with verified completion; per-operation staged verified output ≤512 MiB, including manifest/metadata. `log --limit` can bound output but never required validation prefix. No pagination, partial workspace or false complete. |
| Local protected material | Per workspace quota 2 GiB protected staging/generations/packages/transitions (excluding live files); reserve capacity for old/new base, one unsubmitted/pending package, last rejected package and journal; preflight exact required bytes and filesystem free space, fail closed, preserve all reachable artifacts. No cleanup of pending because quota/age. |
| Authority process | Bounded 512 MiB spool per command; initially at most 8 active serve processes per host, one SQL session per ordinary command plus short operation/admission transactions per DD-01; operator limits via trusted host/RDS, no new scheduler. Configure capacity to permit independent Strands and recovery operations; no starvation claim. |
| Timeout | Initial transport connect 10s, bounded inactivity 60s, overall command budget 900s, SQL lock wait 30s, statement 300s (operator adjustable only within tested profile). Before any accepting send, timeout may be retryable; after ambiguous send always original UNKNOWN/pending. Never cancel-and-replay or use timeout as terminal. |

These are proposed support boundaries, not observed maximum performance. Exact byte accounting includes content, metadata, encoded controls, directories, spool and artifacts as relevant. Use streaming hashes and ordered prefix scan; do not hold entire historical contents in memory. Offline full verify may stream all retained historical bytes; no blanket cumulative retained-byte cutoff that makes admitted history unverifiable, practical disk/time bounds must be tested and documented. No synthetic terminal when storage exhausted; if genuine result/resolve cannot persist, preserve UNKNOWN, stop new acceptance, operator expands resources. Enforce limit+1, invalid length/overflow before allocation/acceptance, low-disk/fsync errors and in-flight resource failure; for large bounds use test parameter reduction plus actual declared-boundary tests. JSONL output limit is explicit failure, no successful prefix; bounded historical log may restrict returned rows, never history validation. DD-05 engineering stage can revise proposed numerical envelope with evidence and approval, never silently alter frozen semantics.

## 4. Fixture oracle and evidence contract (D05-03)

Independent state model is test-only: immutable per-Strand list of expected accepted revisions, stable symbolic identities mapped once to actual allocated UUIDs, path→asset/version/bytes map per expected revision, tombstones, transaction metadata exact bytes, four-part request outcomes per logical authority, current role membership. Compute expected transitions from fixture actions, not from Dot diff/SQL rows; map authority-generated IDs by first verified allocation then assert exact identity relations/uniqueness. Keep independent full expected snapshots in test fixtures (not production history storage). Authority observer compares CLI bytes/digest/manifest, SQL rows/constraints/role effects, filesystem and local journal (trusted observer only), terminal records and exact complete output markers. Oracle predicts permissible winner for races by explicit barriers/order; for truly simultaneous race exactly one of enumerated allowed complete outcomes, not hardcode winner. Assert no extra revisions, no changed immutable rows, no partial effects, no disclosure beyond admitted batches. Use synthetic inputs, fixed seed and reproducible event schedule; UUID generator deterministic only fixture injection, production cryptographic UUIDv4. Never mock away SQL transaction, filesystem fsync, SSH authorization in integrated acceptance.

Evidence per case: requirement/AT/test ID, fixture SHA, independent expected-state digest and assertions, build/commit/environment, exact command args (synthetic), stdout/stderr/exit and stream completeness, authority SQL observation and local state, timing/fault position, observed result, PASS/FAIL/BLOCKED/NOT_RUN, reviewer and rerun ID. No leaked keys/real customer data. PASS only actual independently verified execution, no document-based pass. Negative tests compare both existing/nonexistent unauthorized resources and no protected output/effects. Test suite matrix generated from 39 Must; coverage checked mechanically against SRS IDs, H07/T04/T05 excluded explicitly; no requirement disappears due to failed or deferred test.

### 4.1 Canonical golden vectors (calculated fixture constants)

Encoding pinned by DD-01 §3.1 and DD-02 §6, not a new format. UUID fixture U(n) = `00000000-0000-4000-8000-` followed by n as 12 lowercase hex digits. Repository=U(1), Strand=U(2), owner=U(3), request=U(4), base R0=U(5), R1=U(6), Transaction=U(7), Asset=U(8), Version=U(9). Empty genesis base seq=0 count=0; old/new .dotignore absent. One ADD path facts.md, exact bytes hex 68656c6c6f0a (hello LF), length 6. R1 seq=1, one ADD, no prior version. Hash lowercase SHA-256.

| Field | Expected hex |
|---|---|
| content digest | 5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03 |
| base_manifest_digest | e6ab759922f1871b4be44a71559542423977fa561255591ec64c90cd1d2996db |
| asset_digest (one ADD) | a2dfd844961cc446c0326e1c1ca195d4d1497d224d8c1fc2834495af860114ad |
| genesis revision change_digest | 600eec6d85ba38cbbc420997f2f22f2e9f8330c5f06021dd36b74c7321360578 |
| R1 revision change_digest (Message 修改, Context absent) | 4ca9aa684cbebaf90d87bc45fed1b59457d669ce66f6311e7bfb01bf69ae0889 |

Message 修改 has six UTF-8 bytes. Context absent is not empty; literal JSON context in row below is exact UTF-8, not serialized again. ASCII spaces in fourth row are significant. Descriptor hash is transport hash of complete canonical descriptor, not input_digest.

| Message | Context | metadata_digest | input_digest | descriptor SHA-256 |
|---|---|---|---|---|
| absent (encoding negative; ADD cannot accept) | absent | d24e4bad0b7273e5ccf8fa909077b7fe0f654bf9250684d1a161a55af69a622c | 65c0f50209a88fbf5e6dd54eae8dcbbd04113a1aafb41c52f432e7f025aa7cf5 | 21f6e2029482ed11db47320cdcb867215734c86d4ad690ffe993943abac457ea |
| 修改 | absent | 0a25cb71baeaa3935037bc277aaa5e5a392e5ebf34de0c62900aed507467599c | d1b45f641c3f504d14328c56f298d2746c2fd702f5afbdbc82e8924aece9ebe4 | b299133c9b6234b83533df578f46626d41d8316b20b85af396e638f39532044d |
| 修改 | empty present | 0236b2f8a79bd6aa7113a171546f292ca588f24c859d1953872fdb207701d667 | 46d50e4b9ab44e866d7859d963b56847130c27640e2c19c54725d8befdac34f0 | e8f96e514029724841f600f45e514dec2b73e7f5e1d5fc2bd7e891a40fd87890 |
| space+修改+space | {"evidence":"E1"} | a0034e222dd1a10441b43340a15e1eefa46da288fbda70a1067af22ed5a27468 | bef2f025967a5143c13c3581f386932f1df85e8523522752521e7bf96ff1f662 | 51adad81f3ddd0f6e88448b0c8576e5fba254ccb6f76ad0d6e606e1d8ae73fc5 |
| 修改 | {"evidence":"E1"} | 16ed12dd571e94b4877a1c5e8554859e24d809248b6ce6d50d36d942b3ce89be | 53787ae719b1921991af754d7af86aed8da78bd66e6d9694095f0a9d82a143d6 | f88e78fe8b9e1511379ff529c9effde23ed94b0c3a1aaaa5fba0014574b8c316 |

Separate zero-change descriptor (same empty base/key fixture, change_count=0): asset_digest 294181061e52a29ed00e29c9ccd55ad48a5501be4986ad14fb2b080f5e7b92cb. Absent metadata input_digest 5ca3da869e83fb7af666211579772262474c25010ab8130d7fa1bfaa5fc61732 gives valid NO_CHANGES terminal; Message 修改 absent Context digest 23d29ec801906fb495bfa8b3f2ceb9e9c5c3c7c2db3d108527945076ef158e18 gives METADATA_ONLY terminal. Execute in isolated fixtures so keys never reused with different input except intentional mismatch tests. No revision either case.

Implementation acceptance independently regenerates fixture bytes with Python and Go, compares raw canonical bytes and hashes, runs actual CLI/server verification with fixed fixture identities. Add independently generated MODIFY/DELETE, multi-record ordering (path order vs Asset UUID order), old/new rule bytes, Unicode case/NFC/NFD distinct paths, present-empty vs absent, metadata/identity/tombstone substitution, invalid flags/count/order/length, overflow/trailing bytes, forged base/stream hash, wrong asset-only --expect, changed message/context after review, swapped digest, old binding replaced. Validate exact V2 revision commitment from actual rows, never using only stored expected hash as oracle. No production deterministic UUID generator.

## 5. Reference scenarios (D05-04)

Reuse normative reference-scenarios.md S1 long-lived application state, S2 evolving memory, S3 knowledge collections (200 text/structured/binary fixtures) and P01–P10. All three use same CLI/roles/storage model, no consumer-specific core type. Independent fixture callers implement domain constraints themselves; test same application identifiers in separate Strands, application rejects illegal candidate while Dot accepts domain-neutral bytes if explicitly authorized, and changes schema/asset layout without rebuilding history. S3.7 old-backup expectation interpreted with approved BR-I03: no old false continuity, separately exercise controlled-loss new lineage. No actual AI/model call, paid inference, external send or live customer data required.

### 5.1 S4 · Phoenix Business-style longitudinal customer (synthetic, test caller only)

Customer C in tenant Repository, other customer D independent and another tenant inaccessible. Start genesis then files:
- understanding.md (current customer understanding with explicit evidence refs);
- opportunities/O-001.json (stage/need), objectives/G-001.json (goal), activities/A-001.json (next action), evidence-index.json (references to independent synthetic immutable messages), product-notes.md (unchanged in selected runs).
Ordinary files, not mandatory ontology or new Dot objects. Fixture messages independently retained by synthetic app; no real email/WhatsApp, no actual Business repo implementation. Timeline deterministic: initial inquiry about price; confirm capacity/model; clarify installation timing; buyer corrects earlier understanding; seller responsibility remains open; financing/after-sales constraint changes strategy. Expected files/bytes authored from fixture, not generated by LLM. Use several thousand synthetic accepted prior revisions in long variant (3,000 representative five-year trajectory; benchmark 100/1,000/10,000 separately). Each accepted Run updates actual complete set, e.g. understanding + opportunity + objective/action plus reason/evidence Context; unchanged product-notes retains version identity. Corrections are new versions, never overwrite past. Include logical deletion/recreation of obsolete action with new Asset ID, precise old reference and unchanged active responsibility.

| Phase | Action and independent expected outcome |
|---|---|
| C01 | Checkout fixed latest complete customer assets; verify current bytes, scope and IDs vs oracle; no per-asset remote loop. |
| C02 | Simulated new inquiry, edit ordinary files, freeze complete diff and view; app validates evidence/constraints, derives exact metadata/full digest, durably saves authority/key/base/digest, approves/persists approval. No remote history yet; ignored or invalid changes correctly handled. |
| C03 | Commit --expect; single atomic revision/transaction, only actual changed assets new versions, precise provenance. No app history tables, second acceptance authority or remote prepare. |
| C04 | Competing edit same base in separate workspace plus independent D update; one same-Strand winner, stale candidate retained; other Strand independently advances. No auto merge/replay. |
| C05 | Drop connection after DB commit before reply, crash client or caller log append; retain original pending and gate, result/authorized resolve original, recover exact accepted Rn even after Rn+1; retain post-freeze live edits. |
| C06 | Crash before accepting send, race original delayed packet against explicit resolve; one irreversible outcome, no fabricated digest; rejected/unknown candidate retained. Test revoked writer and scoped Admin exact recovery. |
| C07 | Read past judgments, exact old references, transaction reason/evidence, historical diff, deleted asset bytes; compare any sampled historical revision and full transition sequence to independent oracle. Current business conclusions not retroactively substituted. |
| C08 | Simulate known loss of suffix on isolated backup, fence old lineage, approved new lineage/current grants; old UNKNOWN and references not rebindable; new safe customer work uses new base/key/approval only. Synthetic caller demonstrates gate retirement without terminal fabrication; actual consumer joint acceptance remains separate. |
| C09 | Consumer refactor adds/renames ordinary file schema (delete/add, not inferred rename); same CLI and infrastructure, historical references stable; no new core semantics. |

S4 is a reusable engineering reference to Phoenix Business value, not formal consumer integration. The long fixture can be generated by deterministic authorized commits; setup via test-only bulk fixture loader allowed for targeted benchmark/corruption cases only when independent oracle verifies complete canonical valid history and clearly labels setup (not acceptance performance evidence). At least one full end-to-end 3,000-revision longitudinal variant uses actual supported commits for growth; if resource budget/time prevents, report NOT_RUN/BLOCKED, no claimed acceptance. Do not call real models, recreate production customer assets, or use live channel dispatch.

## 6. All 39 Must acceptance mapping

Every row maps existing BR/AT suffix to specific suite case and independent expected positive/negative observation; reference fixture steps and fault suites in §7 augment these, not replace original SRS assertions. H07/AT-H07 deferred; T04/T05 retired. No new Must ID.

| BR / AT | Test ID | Positive / negative oracle |
|---|---|---|
| M01 | M01-scope | Two Repos/three Strands initialized; only target head advances, unauthorized scope invisible. |
| M02 | M02-id | Same bytes distinct Asset IDs; modify/revert new versions same Asset; delete/recreate new identity, no rename inference. |
| M03 | M03-version | A changes, B unchanged reuses version; exact old A bytes; version ≠ digest. |
| M04 | M04-snapshot | Rebuild three complete Rn maps and compare every byte/ID; rejection no advance. |
| M05 | M05-delete | Tombstone hides live item; authorized old bytes accessible; no history mutation. |
| M06 | M06-mixed | JSON/MD/binary/empty exact round trip in one commit; invalid/oversize member rejects whole. |
| M07 | M07-model | S1–S3/S4 same six concepts/CLI; application refactor/domain rules outside core; inspect no extra public types. |
| H01 | H01-list | Authorized full Repo/Strand/manifest at pinned revision; denied scope undiscoverable. |
| H02 | H02-bytes | Read old version and exact metadata/identity, corrupt/missing/denied never current/empty fallback. |
| H03 | H03-ref | Old Asset/Version/Revision/Transaction resolve exact scope; wrong namespace/scope and retired lineage fail without rebind. |
| H04 | H04-pin | Read R1 while R2 accepted; continue exact R1 if authorized; revoke stops next admission/no complete. |
| H05 | H05-log | Three accepted plus rejected; only accepted history/actual exact metadata; no candidate history. |
| H06 | H06-diff | A modify/B delete/C add/D unchanged, revision/version diff including recreated path; protected full frozen bytes/diff, incomplete fails. |
| T01 | T01-one | Offline edits/freeze/upload interruption no accepted history; one commit/no push; rejection preserves candidate. |
| T02 | T02-atomic | Multi-file change + revision/metadata/result in one SQL transaction; fault before/after boundary old or new only; actual reviewed descriptor match. |
| T03 | T03-base | Valid base/auth succeeds without manual condition; stale, corruption, revoke at acceptance reject, no TOCTOU. |
| T06 | T06-race | Same base concurrent one winner; different Strands both succeed; no automatic merge/global business uniqueness. |
| T07 | T07-key | Full key per owner/scope, replay original after later head, changed input exit9, unbound barrier survives restart; old-lineage key never reinterpreted. |
| T08 | T08-terminal | Read-only result absent UNKNOWN; owner/authorized Admin resolve races delayed commit; irreversible original terminal, denied unchanged; lost reply recovery. |
| T09 | T09-domain | Caller refuses invalid domain/external constraints; ordinary control assets opaque to Dot; no claim external effect atomic. |
| T10 | T10-single | One Strand multi-asset success; mixed Strand/Repo request reject atomically, never split. |
| W01 | W01-complete | Whole scan incl tracked ignored paths, expansion E/Q/W across update/restart, root .dotignore rules, no add/rm/partial, scan errors not deletion. |
| W02 | W02-increment | First complete checkout; modify one asset, only necessary scoped bytes transfer, full expected state unchanged elsewhere. |
| W03 | W03-transfer | Mixed file stream interruption, bad content/limit/missing END no partial acceptance/disclosure or materialization. |
| W04 | W04-journal | Freeze exact immutable views, approval/pending pre-send, dirty/update collision, double crash, accepted R2 vs R3, detached loss/retired old workspace. |
| A01 | A01-roles | P01–P05/P08–P10 Read/Write/Admin inheritance, SSH principal, own/other key, grant scopes; partial restore withhold inherited Admin. |
| A02 | A02-noleak | Denied existing/nonexistent asset/Strand/digest/result indistinguishable protected outcome; no cross-scope reuse/output. |
| A03 | A03-revoke | P06/P07/P09 per-frame ≤64KiB admit under fresh rights, revoke ordering, final marker; accept/resolve/grant recheck. |
| A04 | A04-cli | Shell + two independent language callers, exact structured output/argv, no SDK or SQL on client normal path. |
| A05 | A05-ssh | Strict host key/identity, no arbitrary command/shell/forwarding, no RDS credential/Agent protected state access, wrong lineage rejected. |
| A06 | A06-status | All frozen exit/status/outcome/local_state combinations; malformed frames/version, no data/diagnostic mixing, no false complete. |
| I01 | I01-integrity | Inject missing tombstone/header/content/transition/reference/accepted association; prefix and full verify detect, no fabricated terminal. |
| I02 | I02-crash | Commit/resolve boundary fault, duplicate delayed replay, pending recovery; retired lineage only explicit new baseline, original unknown preserved. |
| I03 | I03-recovery | RDS logical failover; continuous restore preserves X/Y/current grants; stale backup not old service; approved fenced loss new lineage, permissions/refs safe. |
| I04 | I04-governance | Ordinary role cannot edit/delete history/terminal; logical delete keeps old bytes; unsupported purge/archive/rename rejects. |
| N01 | N01-bounds | At and just above every §3 limit; no truncation/partial acceptance; accepted history still readable/recoverable. |
| N02 | N02-reuse | Same core normal CLI two-call trusted flow, no app manifest/scan/diff/second authority; integration static + actual S4. |
| N03 | N03-three | Execute all S1–S3 positive/negative without domain-specific storage/types, exact opaque metadata. |
| N04 | N04-evidence | Independent rerun, pinned fixture/build/environment, every Must evidence and oracle; missing evidence blocks acceptance. |

## 7. Cross-cutting fault and security campaign (D05-05)

Run isolated fixtures, deterministic barriers (test-only process/SQL/network hooks excluded from release) and independent observer. No production failure injection. Each case specifies pre/post oracle; repeat with appropriate order reversal and restart. Fault injection not a new runtime feature.

| Suite | Required cut points / invariant |
|---|---|
| F-SQL | Before accepted insert, each content/history/result/head insertion, re-read commitment, SQL commit before/after response, rollback; process/DB termination; never partial accepted state. Resolve barrier and grant changes similarly; lock order repository then Strand; actual nonowner grants. |
| F-RACE | Same base first write, disjoint Strands, accept vs resolve both orderings, duplicate same key/same and changed input, revoke vs accept/resolve/stream admission, repo admin revoke and contained Strand operations. No deadlock success ambiguity; observe allowed complete outcomes. |
| F-WIRE | Invalid UTF8/JSON/types/length/version/unknown frame, split streams, truncated bytes, wrong stream checksum, missing END/trailing frames, disconnect at every request/control/byte/reply/END boundary; one command/session, no transparent replay; authorized in-flight bytes only. |
| F-LOCAL | Registry reserve/mkdir/identity publication, package artifact fsync, state rename before directory fsync, PENDING before send, terminal receipt before local finalize, each transition file/dir/cursor boundary and READY; process kill and second crash/power interruption after restart re-sync. Proven old/exact target or blocked, no mixed READY/overwrite. |
| F-REVIEW | Read-only diff/status don't invalidate package; new freeze replaces; post-freeze edits; actual candidate tamper, metadata changes, expect asset_digest, approval persistence failure, crash after durable approval before invocation, detached loss of original association vs complete four-part key/binding/base/full digest. No old approval authorizes changed input. |
| F-IGNORE | R1 ignored scratch/customer.csv, R2 removes rule via update; durable warning E/Q/W across crash, status/diff/freeze/direct commit, rejection/replacement/re-ignore/update, post-freeze edits; warning pre-send exact paths; root .dotignore directory/descendant invalid on authority/scanner/history; ignored collision never overwritten. |
| F-CORRUPT | Privileged test-only mutate/discard one tombstone, transition, equal-count record, accepted result/header/input/metadata, content length/bytes, missing revision/genesis or invalid path; verify complete required prefix detects before successful protected disclosure or accepting new change. Missing accepted link never creates absent-key barrier. Full verifier hashes all history. Do not claim arbitrary coordinated privileged rewrite detection. |
| F-AUTH | P01–P10; exact grants, actual SELECT lock_guard negative/positive, no history UPDATE/DELETE, wrong scoped owner, hidden resource existence, SSH forced command/subsystem/env/forwarding, Agent tries sibling state/SSH/DB, revocation before each frame/END. Use actual standard DB role and real OS isolation. |
| F-LOSS | Whole-consistent backup, accepted X/barrier Y/revoke after earlier point; complete continuous restore with known fenced boundary, compare original results/grants/refs; stale backup can't masquerade as continuous; approved new lineage with current permissions, no old cross-lineage replay/result/ref, unknown retained. Old host unproven fence/corrupt restore/no approval fail. Repository Admin partial A/B/C grant case. |
| F-LIMIT | Low disk/quota/invalid size, memory bounded parsing, oversized frame/path/argv/history/output, timeout before/after accepting send, role denied; explicit failure, no silently dropped rows/paths or pending cleanup. |

RDS separate acceptance (authorized isolated instance only): actual PG17 minor/edition/VPC/TLS/role and logged/fsync/synchronous_commit settings; run nonowner lock and core atomicity/idempotence, provider managed planned switchover or approved connectivity disruption on same logical endpoint, reconnect original result (no node identity pin/manual activation), lost reply, backup/PITR restore to isolated instance, both DD-04 recovery paths, current permissions including inherited Admin, stale endpoint fenced. No requirement to force cloud disaster or prove zero loss. If actual RDS permission/capability/restore test unavailable, mark RDS acceptance BLOCKED; local PG does not substitute. No RDS purchase/charge or failure drill without approval. Record actual provider operation IDs and costs when authorized.

Joint consumer acceptance explicitly retained (Business owns actual consumer tests after separate consumer implementation authorization): J-FREEZE-IGNORE-01, J-DISASTER-REBASE-01, J-DISASTER-GRANT-01, J-DISASTER-BATCH-01; synthetic test caller covers infrastructure side and independent gate behavior only. 5,000 synthetic customer batch, no-risk common approval, unknown cognition old result stays UNKNOWN, uncertain dispatch isolated, current authorization changes, batch crash/retry and membership fixed, no precreated workspaces. Actual Business G-INTEGRATION requires its own evidence; do not conflate synthetic tests with formal integration.

## 8. Long-history measurements (D05-06; DD-04 P2-02)

Mandatory engineering measurement task, not numerical pass/fail target. Same L1 platform, deterministic seeds, one Strand per scale N=100/1,000/10,000 accepted Revisions (exclude genesis), approximately five distinct actual asset transitions per revision, fixed current live cardinality (e.g. 200), controlled 1/4/16 KiB content mix and churn/add-delete cases with independent oracle. Report actual transitions, content distribution, unique vs reused bytes, table/index sizes, current manifest count. Setup fixture method and elapsed setup separate from measured operations; full verification and canonical completeness before trials, no cache/checkpoint shortcuts. Benchmark one changed asset and five-changed asset commit on cloned equivalent fixtures (avoid benchmark mutation confound), complete checkout fresh empty root, exact single-asset history/version query at pinned head, clean incremental update changed one asset, same data/role and approved validation scope. Report current history and post-op oracle. At least 5 measured repetitions per operation/scale, 1 warm-up separate; cold environment documented (do not claim flushed RDS caches), report raw samples, median and range, p95 only with sufficient samples (≥20); retain failures/timeouts, not just successes. Test local PG first, actual RDS subset/full profile when separately authorized; distinguish results, do not extrapolate cloud latency from local.

Instrumentation in trusted test environment: wall clock monotonic elapsed, SQL transaction lock wait and hold interval from actual acquisition through commit/rollback, prefix scan/validation duration inside lock and ratio to hold, authorization overhead; query rows/bytes returned from DB (driver instrumentation, not claim disk I/O), available PostgreSQL buffer/read stats separately, SSH application payload/control/framing and wire bytes if measurable, changed content bytes vs unchanged reused; table/index/TOAST physical sizes from PG, total logical retained unique content bytes and logical history/metadata bytes; state exact denominator and compute storage amplification relative to unique content and logical retained history separately; spool/peak RSS where supported. No new persistent telemetry mechanism. Compare growth curve, identify whether SQL scan, CPU hash, network, lock or storage dominates, record resource/cost profile. No pre-designed cache/checkpoint/Merkle, no reduced prefix validation. If measured limits make intended usage impractical, propose evidence-based narrowly reviewed optimization retaining all integrity/authorization invariants. Report actual results only after running; no performance pass threshold, cost-saving/ROI promise or forced budget split.

## 9. Implementation slices and gates (D05-07)

Priority: asset/version semantics, transactions, history/references first (~80% suggested attention, not budget quota); CLI experience then minimal deployment. One executable, no new independent platform. Each slice needs explicit prior implementation authorization; G-DD approval alone closes design, not permission to spend or deploy.

| Slice | Deliverable / prerequisite evidence |
|---|---|
| E0 / M0 | Pin Go patch/dependencies/build, Linux/fs and local PG17 fixture, independent oracle and golden vectors, migrations exact schema and privileges; no consumer implementation. Review design-compatible scaffolding and baseline fixtures before core work. |
| E1 | Store, six concepts/ten tables, stable identity/versions/contents, exact history/tombstone/commitment, snapshot/diff/verify; test M/H/I and actual role grants. |
| E2 | Atomic acceptance, scope lock order, request result/resolve and auth, replay/no-op/stale, independent races/corruption/fault SQL; no local CLI dependence to prove core invariants, then integrate actual transport. |
| E3 | CLI/SSH framing, complete workspace, freeze/full input guard, incremental bytes, pending/local crash recovery, ignore and trusted caller flow; actual end-to-end S1–S4, P01–P10, F-LOCAL/WIRE. |
| E4 | Long-history benchmark at 100/1,000/10,000, longitudinal S4 and limits, independent verification of all local cases; address correctness blockers before performance proposals. |
| E5 | Separately authorized RDS actual profile/permissions/TLS, backup/continuous and loss recovery drill; complete 39 Must evidence + separate joint acceptance obligations and independent rerun; no new cloud coordination. |
| G-DOT | Formal independent release review of frozen build/docs/support limits, every 39 Must executed and passed with correct evidence, no unresolved correctness/security blocker, actual RDS target evidence, known limitations disclosed, benchmark report available (not numerical gate). No automatic public release. |
| G-INTEGRATION | Separately authorized Business consumer DD/implementation and actual J-* tests, reference integration and regression, current business approval; Dot release is not consumer deployment readiness. |

G-DD close requires all five approved DD volumes pinned, 39-case coverage matrix, independent review, no unresolved blocking design issue and explicit owner approval. PoC/engineering budget and permission separate. Use private repository/isolated CI, no production data or secrets; keep reproducible fixture/evidence manifests and review notes. Local test resources only after engineering authorized; actual RDS costs, backup restoration, external actions, model calls and production deployments separately approved. Do not create a second reference storage implementation for ROI comparison; independent oracle is test-only. No architecture gate requires benchmark target or quantitative integration-cost reduction. No implementation or tests executed by this DD.

## 10. Review disposition

DD-05 V0.1 ready for independent review D05-01–07. Explicit decisions to confirm: Go/Linux/PG profile and L1 support envelope, coverage of frozen SRS, independent oracle/golden fixtures, core-first delivery and long-history measurement, real RDS vs local evidence distinction. Six concepts, DD-01–04 contracts and Business V0.4/AS V0.6 unchanged. G-DD OPEN; DotHub deferred; H07 deferred, T04/T05 retired. No paid calls, cloud provisioning or formal coding authorized. This is the final detailed design volume, not an acceptance report.
