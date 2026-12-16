# Repo-Local-01 V0.3 — impact, decommission and acceptance map

> **Current disposition (2026-12-16 12:00 BJT):** implementation independent review, Foundation and [1k/10k calibration](../engineering/Repo-Local-calibration.md) passed; owner accepted 10k performance and cancelled 120k physical/joint 200k metadata acceptance for this milestone. Design-stage gates below are historical. Existing safety/resource bounds remain, no larger-capacity claim, E5/merge/deployment separately gated.

**Design-only review candidate.** PR #21 baseline 1906e36; see [Repo-Local-01 V0.3](Repo-Local-01.md). Owner R01–R12 were closed at V0.2; V0.3 only addresses three final findings. Actual code remains unchanged. No production data inspection, SQL migration, tests or deployment authorized/executed. All historical evidence retained. G-RL then separate implementation authorization.

## 1. Decisions, direct impact and removal

| Owner item | V0.2 location | Consequence |
|---|---|---|
| R01 cancel full Update | §1,3,4,7 | No catalog generation/member, full catalog watermark/observation, collection refresh lock/plan/coordinator, bulk incremental scheduling or partial-success recovery. |
| R02 unique names | §4.1, DD-01 | DB C collation, UTF8 1–255 byte exact component CHECK + UNIQUE(repo,name); all create/wire/client checks same; no remap. Preflight real rows before constraint; duplicate/invalid blocks implementation until safe handling. |
| R03 Add | §6 | Minimal immutable terminal receipt for CREATED/REJECTED; same request replay, safe path release only terminal or proven no-send, lost/uncertain retains. |
| R04/R05 checkout/update/CLI | §4.2,7 | Exact Repo+name resolved to Strand UUID, normal root/dir forms, root no-target Update/Commit fail, discovery only via strand list. |
| R06 clone authorization | §5 | One fixed complete Catalog + last lightweight fresh Repo admit, fallback only negotiated unsupported. No freshness check/second catalog state. |
| R07/R08 physical/publish | §2,5.3 | Runtime fd/path checks, selected Strand root/transition anchors; no global/whole-Repo identity registry or parent ticket/lock; private seal, no-replace rename, durable marker and exact instance confirmation. |
| R09 DB | §3 | 1 singleton, workspace, add_intent, checkout_intent; local state known_head; no second remote directory copy. |
| R10 normal reliability | §6–7 | E3/E4 original freeze, pending, accepted history, all per-Strand crash/durability and strict identity rules remain. |
| R11 performance | §8 | 1k/10k clone targets; single operations and concurrence. Old whole-update perf stored as historical only. |
| R12 consistency | all | Impact/CLI/HLD/SRS/DD/roadmap amendments; retirement explicit; formal gates unchanged. |

### V0.3 targeted deltas (no extra infrastructure)

| Finding | Contract and source impact | Acceptance |
|---|---|---|
| V03-R01 P1 | DD-01 §3.2 existing validated pinned prefix, DD-02 read-only negotiated known-head expectation/attested pinned current HEAD, DD-03 state publication and normal Checkout/Update: a more advanced head must contain exact old Sequence and Revision. Adapt existing snapshotData in internal/store/snapshot_session.go and existing prefix reader, wire/snapshot.go and SSH/client verification, workspace state/update/checkout/finalization tests. No new history chain/table or business commit wire/key change. | V03-T01 genuine higher but formerly known Revision replaced; full old state preserved; genuine growth and historical pin positive. |
| V03-R02 P2 | Clone/Init private durable IO completes before final admission; fresh authorization immediately before no-replace rename. Confirmation same ordering before READY marker. Reorder existing coordinator, no remote locks. | V03-T02 actual order/time, revoke during IO aborts, legitimate growth still succeeds. |
| V03-R03 P2 | Initial publisher holds existing per-Repo structure lock exclusive across rename/READY; correct atomic temp marker→fsync→rename→parent fsync; confirm under same lock rechecks marker, ready-only fast idempotent confirmation, normal short shared entry gate. No external stage lock/ticket, no full scan on ready. | V03-T03 real concurrent confirm/normal command, kill and sync cut, preserved edits/Pending. |

## 2. Contract map — effective candidate, not dual runtime

| Docs | Changes |
|---|---|
| DEFINITION / HLD | Repo 0..N, .dot local and Client trust independent, unique name = directory; only whole Clone at init; per-Strand selective checkout/update, ordinary trusted user; no staging. |
| SRS BR-M01/W01–04/T01–03/T06–10/A01–06/I01–03 | Preserve 39 Must. Update AT-M01/W01/W04 with zero/unique names, per-dir scope, original Add positive/negative terminal, name migration preflight and per-Strand head-watermark/normal recovery. No cross-Strand changes. |
| DD-01 | Replace broad/nonunique Strand label rule with actual DB check and unique scoped text; one minimized receipt (terminal both outcomes) and exact same key handling; read-only Repo admission/lookup reuses existing auth. No change to authoritative accepted business digest, schema of business history, roles or actual recovery outcomes. |
| DD-02 | Current command table and locator amendment revised directly: root no-target update/commit rejected, dot checkout name, single Add, strand list read-only, init/clone empty, strict terminal output; original detached exact recovery. |
| DD-03 | Per-Repo SQLite and single state known_head; no catalog generation or shared observation; selected physical anchor, one final durable init rename, secure confirm; normal per-Strand state/freeze/update journal unchanged. |
| DD-04 | Include terminal create receipts and their exact bound identity/Genesis in backup/reopen and proof of continuity. Different lineage never recreate unknown, no body of RDS policy change. |
| DD-05 / traceability / reference scenarios | revised T01–24 (see §8 V0.2), exact case tests, small fixture + actual SSH/PG/ext4 regressions and 1k/10k. Remove whole repo update, legacy duplicate mapping from new scope; retain old results and 39 Must evidence. |
| Registry-Scale-01, Repository-collection, Repo-Scale-02 | Historical implementation docs: remote complete Catalog + full verified batch snapshot retained; global local layout, collection updates and global watermark/registration now retired scope. Old code not removed until authorized. |
| Repo-Fast-Init-01 | already superseded. |
| README / FAQ / ROADMAP / engineering navigation | everyday examples single Strand update, direct names, on-demand discovery/checkout; current candidate vs existing legacy code/evidence clearly separated. |

## 3. Actual source inventory

The table names actual baseline paths (same source as acd9ca6; doc-only). Plan later remove old active paths, not build another runtime flag.

| Action | Actual components | Required result |
|---|---|---|
| KEEP | internal/history/history.go, internal/binding, internal/store/{commit,commit_wire,result}.go and tests, original authority role/identity/commit logic | Original accepted history/identity, exact keys/digest, verified result, no cross-Strand mutation. |
| KEEP / NARROW | internal/store/{repository_catalog,snapshot_session,snapshot_batch,snapshot_bytes}.go; internal/wire/{repository_catalog_stream,snapshot_batch,snapshot_incremental,snapshot}.go; internal/sshtransport/{snapshot_batch,snapshot}.go | Full authorized Catalog (temporary), full multi-member batch snapshot for clone; single-Strand existing incremental path; stop using batch to drive whole update. Preserve bounded logical content and EOF/terminal classification; adapt name validation for Strand vs Repo separately. No broad legacy creation fallback. |
| EXTEND narrowly | internal/store/{catalog,catalog_wire}.go, resolve_scope in actual snapshot/dispatch path, internal/wire/catalog.go, internal/sshtransport/catalog.go, cmd/dot/catalog_linux.go, serve_linux.go; migrations/0001_authority.sql, 0002_runtime_grants.sql, 0003_repository_roles.sql historic | Add scope name CHECK + unique constraint in new reviewed migration after actual DB audit; create terminal receipt + atomic replay including confirmed rejection; lightweight exact repository_admit_v1 via existing lock/guard (authorized fallback full catalog only on unsupported); exact name lookup in known repo. Future current role/authority independent. DB duplicate rejection independent of caller. |
| KEEP CORE / REFACTOR | internal/workspace/{baseline,generation,scan,root,record,state,pending}_linux.go, record_json.go, freeze_* (cleanup/coordinator/orphan), commit_* (coordinator/finalization/cleanup), checkout_linux.go, checkout_coordinator_linux.go, checkout_intent_recovery_linux.go, checkout_journal_linux.go, update_* (coordinator/plan/txn/retirement/cleanup), storage_budget_linux.go | Existing single workspace byte/identity/durable intent/restart/artifact guarantees; paths relative to .dot; state adds independent known_head with durable same-record publication; selected root physical anchor. Private clone builds final equivalent state without repeated checkout journal. |
| REPLACE | internal/registrydb/database.go, catalog.go; internal/workspace/registry_v2_linux.go, registry_verify_v2_linux.go, locate_linux.go, registration_v2_linux.go, root_creation_v2_linux.go, init_linux.go | One strict DOTL v4 SQLite per Repo, four necessary tables, no catalog/observation/plan/physical rows; exact name local lookup. Remove v3 global schema/open as active path, only explicit format reject. |
| RETIRE/EXTRACT | internal/workspace/collection_v2_coordinator_linux.go, collection_v2_storage_linux.go, catalog_observation_v2_linux.go, collection_batch_linux.go, collection_linux.go | Remove whole update and observation system/refresh lock/plan retirement/state, legacy global slot publication. Extract only complete catalog/query and bounded full-clone Download/Build workers; no durable catalog rows, no batch incremental client application. New private initial builder, explicit private seal, one durable rename. Ordinary single checkout/update keep journals. |
| RETIRE | old v1/global portions internal/workspace/registry_linux.go, registry_capacity_linux.go, root_creation_linux.go, registration_recovery_linux.go; global reserve/claim/physical_binding/collection tables; global config/verify and legacy decoders as runtime paths | Remove cross-Repo capacity/global paths/slot registration. Reuse validated fd/fsync/individual ownership functions after call graph audit. No hidden two registries. |
| REPLACE | internal/hostconfig/client_linux.go; cmd/dot/{registry,checkout,collection,observe,freeze,commit,recovery,log,detail}_linux.go/main.go and parser tests | Client trust only; per-repo lookup; drop parent workspace requirement; lifecycle init/clone/add, unique named checkout, root no-target update/commit refuse, remote discovery list, retain detached recovery/admin; status local only. |
| KEEP/ADAPT | internal/hostconfig/{config,succession,principal_keys,bootstrap,offline}_linux.go | Existing SSH trust and verified succession, detached operations; no local metadata role claims. |
| NEW | Min local lifecycle/coordinator and Add intent/receipt tests; new thin name policy reused by server/wire/registry; migration/provenance and light repo role check, no service | No duplicated business commit system. |

Code-review exit audit active references: RegistryPath/RegistryID/WorkspaceParent/StageDir/openRegistryV2/registryV2/global claim/physical_binding, collection_v2/refresh lock/catalog_generation/catalog_member/catalog_observation/known_pin/collection_update, strand_create, fallback .dot-strand naming, --workspace. Legacy format rejection/doc/explicit detached forms/read-only discovery allowed. No active global implementation, whole-Repo Update, fallback mapping or non-idempotent create; no client performing batch incremental update. Preserve underlying wire batch limits/security tests (full Clone uses protocol); no need to remove proven generic wire internals solely because V0.2 never schedules whole-Repo incremental transfers.

## 4. Acceptance impact

- Independent real PG schema/grants: pre-migration SELECT audit count of illegal/duplicates in current actual scope (no mutation); database-level CHECK incl UTF8 255/256 bytes/reserved and UNIQUE(repo,name COLLATE C), direct SQL failure, cross repo and case distinction; add receipt FK/check and immutable grants; legacy corrupt invalid output fails closed. Scenario races across two clients, committed response loss, stable rejected receipt before release and replay after local claim removed, denied/timeout unknown preserves, exact original key/identity/lineage.
- internal/workspace registry/root_creation/registration/collection/init/checkout/update/commit/freeze tests, internal/hostconfig/client_linux_test.go and cmd/dot parser tests convert fixture builders to one Repo local format. Remove legacy whole-Repo Update/collection plan and remap tests from **current** suite only when replaced by T01–24 or explicit retired-scope test (root update rejected, name conflict rejected). Keep all old single workspaces crash/restart/durability, path/security, metadata/base/accepted result negatives. Real empty Repo/Init/clone publish confirmation.
- tests/sql/{setup,constraints,privileges}.sql adapt in implementation; golden tests/fixtures/golden.json and tests/oracle history/input unchanged. Existing tests/ssh/{fixture,checkout_fixture,agent_fixture,approval_fixture,lost_ack_fixture,succession_fixture,principal_fixture}.sh, permission_caller/scenario_caller.py and e4_capacity/history/query fixture: new real CWD paths, single-Strand update, approval exact bytes, detached result, permissions, legal succession. Harness isolation tested as optional stricter profile; ordinary trusted Dot and metadata access not conflated. Add client PG/SSH integration and actual filesystem SIGKILL boundaries. Regular Foundation must execute small versions of new scenarios (not scale env skip).
- tests/scale/{client_setup.sh,repo_fixture.py,repo_trial.py,run-isolated.sh,catalog_boundary.sh,high_reuse_fixture.py}, internal/registrydb/scale_acceptance_test.go, internal/workspace/registry_scale_acceptance_linux_test.go: convert clone expected path from UUID to exact unique fixture label, validate all real files/pins/state/manifest and new schema, SQLite size and inode counts; calibrate no full refresh, instead single-strand add/checkout/update/commit, concurrent independent repos & same repo distinct workspaces. Existing raw 1k/10k full-update and global SQLite measurement archived unchanged. Original formal plan is NOT valid. 120k/200k paused and no scale run now.
- .github/workflows/ci.yml (formerly e0-ci.yml) later adapt existing actual short Foundation, PG/SSH/ext4, explicit new oracles. Longitudinal separately gated, no CI bypass or deletion of unrelated tests; no workflow/source modifications this turn.

| Core requirement | V0.2 new anchors | Retained oracle |
|---|---|---|
| BR-M01/M07 | T01–12/16–17 | zero Repo independent of history, one legal name per repo, no seventh core concept |
| BR-M02–06/H01–06 | T15/21–23 & S1/S2 | immutable actual history/ref/base/bytes |
| BR-T01–03/T06–08/T10 | T06–09/11–15/20–24 | exact business key/input/terminal, independent atomic expected changes, no hidden Add, no unsafe replay |
| BR-T09 | T15/24 & optional harness | business policy separate |
| BR-W01–04 | T02–09/11–24 | full scan/delta, durable state, no file loss, per-Strand known_head, no partial ready |
| BR-A01–06 | T01/06–11/19–23 | authority/owner, fresh role/lineage, complete authorized discovery, strict errors |
| BR-I01–03 | T06–09/16/18–23 | prior unknown state preserved, exact creation/commit terminal and succession |

## 5. Parameter/evidence and retirement constraints

V0.1 design history remains available at acd9ca6; V0.2 at 1906e36. V0.3 is the current design candidate only. Existing code uses global registry v3, permits nonunique overlong Strand labels, has full collection update. Do not mistake proposed behavior for code deployed. After G-RL approve staged clean-format implementation; inventory data and old clients before retiring; no automatic migration/reset or unapproved data deletion, nonempty/dirty/Pending/unknown must be separately safely disposed. Actual remote data check prior to new constraint, record counts and policy decision; approved disposable test fixtures only may be rebuilt. Authority migration/grants and open-session fence explicitly verified. All existing accepted history and results and evidence preserved.

G-RL OPEN; Repo-Local-02/-03 coding, Regression, Calibration not authorized; formal 120k/200k/E5 paused. No PR merge or production action. Existing foundation CI can check design-only diff, not prove V0.2 implementation.
