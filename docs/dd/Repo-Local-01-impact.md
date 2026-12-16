# Repo-Local-01 — implementation impact, supersession and acceptance map

Baseline 27e49b7a8dbd0547d27a20195283022cf1b15c90, PR #21. **Design-only** companion to [Repo-Local-01](Repo-Local-01.md). Inventory is based on the actual baseline Git tree and inspected contracts/source files; replacement/retirement entries are proposed work, not claims about deletions. G-RL and separate implementation authorization required.

## 1. Contract impact

| Document | Old assumption → proposed change |
|---|---|
| DEFINITION, HLD | grouping only, isolated protected external workspace, no add/rm → independent empty Repo, local .dot, directory enrollment Add not staging, ordinary trusted editor; unchanged six concepts and Authority. |
| SRS BR-M01/W01/W04/T01–03/T06–10/A01–06/I03 | preserve all 39 Must; revised directory/lifecycle and local recovery acceptance; no new domain concept or reduced integrity gate. |
| DD-01 | CreateStrand allocates ID each call → minimal atomic creation receipt, exact scope/key/owner/name/Genesis binding, current reauthorization each retry; no change to accepted business history digest. |
| DD-02 | Genesis-only init, standalone workspace, ordinary strand create, --workspace → repository init, clone, add, one positional directory, preserve exact detached recovery and SSH. |
| DD-03 | external absolute Registry/slots/move forbidden → repository-local format/identity/relative lookup; static move, lock order, publication and normal transactions. |
| DD-04 | backup/lineage restore must include create receipt; no new RDS or controlled-loss policy; ordinary copy of local repository is not new Clone. |
| DD-05, traceability, scenarios | local fixture topology, directory commands, zero members, T01–24 + RLA-25..35; preserve prior 39 Must and evidence; rerun affected actual regressions, not historical credit. |
| Repository-collection, Registry-Scale-01 | global claims/registration/collection recovery replaced, retain SQLite primitives and original evidence. |
| Repo-Scale-02 | preserve set-oriented catalog and batch protocol; local v3 layout and old scale fixture replaced. |
| Repo-Fast-Init-01 | SUPERSEDED for implementation; no global bootstrap table or slot promotion scheme. |
| README/ROADMAP/FAQ/engineering navigation | distinguish implementation as it exists from design candidate; new gates and paused formal runs. |

Scoped candidate amendments in the affected documents are part of this review. Contradictory historical text describes pre-G-RL behavior; after G-RL implementation the current operational documents must integrate this contract, remove conflicting command examples and retire old active paths. Historic PR20/21 evidence remains intact; no tests executed for new architecture.

## 2. Source map (actual baseline paths)

| Action | Components | Required result |
|---|---|---|
| KEEP | internal/history/history.go, internal/binding; internal/store/commit.go, commit_wire.go, result.go + tests; authority roles/principal/commit mechanics | Original key, asset/input digest, independent revision, exact result, authorization and history. |
| KEEP | internal/store/repository_catalog.go, snapshot_session.go, snapshot_batch.go, snapshot_bytes.go; internal/wire/repository_catalog_stream.go, snapshot_batch.go, snapshot_incremental.go, snapshot.go; internal/sshtransport/snapshot_batch.go, snapshot.go | Complete catalog including empty; exact pin and bounded batch member/terminal transcript, EOF and exit; limits and error categories unchanged. |
| EXTEND narrowly | internal/store/catalog.go, catalog_wire.go, internal/wire/catalog.go, internal/sshtransport/catalog.go, cmd/dot/catalog_linux.go, serve_linux.go; migrations/0001_authority.sql, 0002_runtime_grants.sql, 0003_repository_roles.sql historic, new explicit migration if needed | Atomic create receipt and reauthorization, one negotiated Add endpoint. Preserve old histories, roles, bootstrap and catalog read. Fence old non-idempotent remote create. |
| KEEP CORE / REFACTOR | internal/workspace/{baseline,generation,scan,root,record,state,pending}_linux.go, record_json.go, freeze_* (cleanup/coordinator/orphan), commit_* (coordinator/finalization/cleanup), checkout_linux.go, checkout_coordinator_linux.go, checkout_intent_recovery_linux.go, checkout_journal_linux.go, update_* (coordinator, plan, txn, retirement, cleanup), storage_budget_linux.go | Keep byte/identity validation, immutable package, durable state, restart guarantees, relative binding. Private clone directly builds equivalent final state, never N ordinary checkout transitions. |
| REPLACE | internal/registrydb/database.go, catalog.go; internal/workspace/registry_v2_linux.go, registry_verify_v2_linux.go, locate_linux.go, registration_v2_linux.go, root_creation_v2_linux.go, init_linux.go | DOTL v4 per Repo, strict schema, relative lookup. Reuse SQLite and fd checks, no absolute global admission. |
| REPLACE | internal/workspace/collection_v2_coordinator_linux.go, collection_v2_storage_linux.go, catalog_observation_v2_linux.go, collection_batch_linux.go, collection_linux.go | New private clone builder and per-Repo monotonic observation/independent update; reuse batch walker/validation, no global claim/slot reserve. |
| RETIRE | old v1/global portions of internal/workspace/registry_linux.go, registry_capacity_linux.go, root_creation_linux.go, registration_recovery_linux.go, v2 global reservation/conversion/physical_binding/claim/collection and legacy loaders | Delete old runtime paths; extract still-shared validated root/fsync mechanisms after call-graph audit. No parallel runtime flag. |
| REPLACE | internal/hostconfig/client_linux.go; cmd/dot/{registry,checkout,collection,observe,freeze,commit,recovery,log,detail}_linux.go, main.go and parser tests | Split Client trust from local lookup; one directory grammar, retire global registry init, Genesis-only standalone init and public strand_create; retain detached recovery/history/admin. |
| ADAPT | internal/hostconfig/{config,succession,principal_keys,bootstrap,offline}_linux.go | Keep Authority trust, SSH forced command, legitimate succession and detached operations; no forced external WorkspaceParent or Registry path. |
| NEW | Thin local lifecycle/coordinator and tests under internal/workspace, Add CLI/wire/store/receipt and Repo-local DB tests | Reuse existing packages; no additional server/runtime. |

At implementation completion audit all active references to RegistryPath, RegistryID, WorkspaceParent, StageDir, openRegistryV2, registryV2, global claims, strand_create, --workspace and registry initialization. Remaining uses must be legitimate old-format rejection tests, documented compatibility selector, detached recovery, or historic records, not a silently selectable old implementation.

## 3. Test/operational inventory and revised oracle

- Preserve golden fixtures tests/fixtures/golden.json, independent tests/oracle, original acceptance history and tests/sql/{setup,constraints,privileges}.sql, adding receipt migration/constraints/grants and atomicity. Actual PG cases: same label race, advanced HEAD replay exact genesis, wrong owner/key/digest, lost ack, revoke, successor. No creation counted as business revision.
- Adapt internal/hostconfig/client_linux_test.go, internal/workspace registry/root_creation/registration/collection/init/checkout/update/commit/freeze tests and cmd/dot parser tests. Retire global quotas only as a retired guarantee; preserve per-Repo capacity, physical binding, exact original pin, pending states, corruption, no fallback, real crash/power canary. Replace legacy v1/v2/fmt tests with explicit new format rejection, not deletes of safety coverage.
- tests/ssh/fixture.sh, checkout_fixture.sh, agent_fixture.sh, approval_fixture.sh, lost_ack_fixture.sh, permission_caller.py, succession_fixture.sh, principal_fixture.sh, scenario_caller.py, e4_capacity.sh, e4_history.py, e4_query_diagnostic.py: build actual Remote+Repo root then Init/Add/Clone, CWD or directory commands. Existing E3 trusted review isolation is a **Harness deployment option**: entire Repo read-only, selected customer mounted writable, .dot read-only/hidden/trusted caller only as chosen; credentials independently restricted. Do not claim Dot protects against malicious local same-UID program. Keep existing exact freeze/approval/lost ACK/stale revision and authority negative oracle.
- tests/scale/{client_setup.sh,repo_fixture.py,repo_trial.py,run-isolated.sh,catalog_boundary.sh,high_reuse_fixture.py}; internal/registrydb/scale_acceptance_test.go and internal/workspace/registry_scale_acceptance_linux_test.go: adapt real per-Repo schema, label→directory paths, assert actual .dot/SQLite/slot/base/live and full-content independent oracle. Replace obsolete global claim contention calibration with local initialization and existing-Repo structural writer concurrency measurement. Old formal plan invalid for new runtime: do not run it. 1k/10k after approval, 120k/200k paused.
- .github/workflows/e0-ci.yml: later adapt Foundation to new command and real/ext4 PG17/SSH cases with small always-run oracles irrespective of scale env; retain long test gates. No changes now. On implementation pushes watch actual CI Run ID via gh run watch --interval 10 --exit-status. Do not achieve green by disabling valid regressions.

| Existing requirements | New anchors | unchanged safety oracle |
|---|---|---|
| BR-M01/M07 | T01–09, T16–17 | empty independent repository and zero new core concepts |
| BR-M02–06, H01–06 | T11/12/22/23 and existing S1/S2 | exact content/history/ref identity |
| BR-T01–03/T06–08/T10 | T10–15/20/22–24, RLA negatives | exact key/input/terminal, no cross-Strand acceptance, no implicit add |
| BR-T09 | T22/T24 & optional Harness fixture | business policy outside Dot |
| BR-W01–04 | T02–06/10–24, transfer & crash negatives | no file loss, full scan, no partial READY, durable journal |
| BR-A01–06 | T01/05–09/19/21/23, auth/CLI negatives | authority/Principal checks, no scope leaks, valid error codes |
| BR-I01–03 | T06/07/16/18–23 + original recovery oracles | verified durable bytes, exact old outcomes, no invented disposition |

## 4. Non-migration policy

No known production local data; only clean new isolated fixtures after approval. No v1/v2/v3 automatic migration/reset and no parallel registry. Close old admission before upgrading; inventory actual registered directories, dirty/freeze/Pending/unknown results, back up metadata and keep external Harness approval association. Only proven disposable fixtures may be recreated; real data requires separate safe disposition against original Authority, preservation of all local modifications, no inference of absence. Old server schema migrations are separately reviewed and preserve authoritative history/roles; one explicit create receipt protocol and fence old write endpoint. No production migrations or reset now.

## 5. Gates

- [ ] G-RL independent review of RL01–12 including create receipt, path mapping, publication/durability, compatibility and removal inventory; owner decision.
- [ ] Separate authorization for Repo-Local-02 and -03, source and retirement audit.
- [ ] Actual Foundation, SSH/PG/ext4 and T01–24/RLA cases, independent code review.
- [ ] Authorized 1k/10k repeated calibration, cost/performance and all safety oracles.
- [ ] New plan and explicit approval for 120k/200k; E5 separate.

PR20 code review/merge and PR21 c8ee32d remote code review are historical. No new implementation/test pass or formal-scale claim.
