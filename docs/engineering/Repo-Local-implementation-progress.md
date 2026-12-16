# Repo-Local implementation checkpoint

Baseline: Repo-Local-01 V0.3, 753bb9f. Implementation in PR #21 remains Draft.
2026-12-16 owner authorizes implementation, not merge, deployment, calibration,
120k/200k acceptance, longitudinal or E5.

## Implemented paths
- Repository-local DOTL v4 four-table SQLite registry, relative workspace
  binding and private initial Clone/Init publication.
- Single Strand Add with durable exact request and terminal creation receipt,
  name uniqueness at PostgreSQL, same directory name, and no auto-binding
  on a name conflict.
- Named Checkout, independent Update and existing freeze/commit/history/
  recovery coordinators using repository-local context. Known head checked
  in the remote history prefix, including explicit older snapshots.
- Canonical user@host:repository.dot Clone/Init address, resolving only an
  already trusted SSH endpoint (no implicit trust); direct relative
  directory operations thereafter.

## Actual verification (not formal acceptance)
- Linux amd64 CGO_ENABLED=0 project build; Linux CLI test binary compilation.
- Native runnable Go wire/store/history/registrydb tests pass; PostgreSQL-
  gated tests are not counted as native execution.
- Isolated original TEST Docker on ext4, PostgreSQL, TLS, SSH, no network
  access outside the fixture. Real TestPostgresStrandAddTerminal and
  TestPostgresTLSLifecycle pass.
- Focused real SSH lifecycle fixture completes: empty Clone and status,
  root Commit/Update rejection, Add and repeated Add, initial real Commit,
  Freeze/Log/Status, nonempty Clone, on-demand Checkout, later Commit and
  Update, name collision terminal and retained local bytes, repository
  move, Init with existing files, subsequent Add, independent SQLite and
  PostgreSQL assertions, local registry verify. Success marker
  REPO_LOCAL_SSH_FIXTURE complete; isolated run exit=0.
- Earlier targeted isolated attempts failed on Add error variable shadowing,
  legacy absolute-path staging recovery, and incorrect test parent
  permissions; these failures were retained and resolved in subsequent
  disposable focused fixtures. No capacity or longitudinal runs.

## Remaining before independent code review
This is a partial implementation checkpoint, not G-RL/Regression closure.
The historical Foundation shell/Python fixtures still exercise removed
standalone/global-registry and whole-collection command forms. Migrate
applicable independent oracles and all normal single-Strand lifecycle,
permission, fault, freeze/pending, lost-ack and succession cases to the
new public command surface; retire only obsolete contracts. Add targeted
crash/known-head/clone-confirm/address/metadata and error-boundary tests,
audit remaining inactive global registry code, and perform a full actual
Foundation run. No historical evidence is overwritten.

## Namespace follow-up (owner-approved, 10:17)
Canonical address is now USER@HOST:NAMESPACE/REPOSITORY.dot. Separate
namespace UUID/name table and repository foreign key; SQL uniqueness by
namespace/name, no new authorization role. Host-only create commands,
exact authorized catalogue locator, repository basename default target.
No silent assignment of existing repositories: migration rejects a
nonempty catalogue; disposable ACL migration fixtures explicitly discard
only their pre-history synthetic record and re-create it with a namespace.
Added cross-namespace same-name positive and duplicate/unknown namespace
negative integration checks; Linux build & native Go subset pass. The
prior checkpoint's Foundation (49699970156) failed on legacy duplicate
synthetic catalogue fixtures; name fixtures updated. Full Namespace PG/SSH
validation pending new Foundation; no claim of pass. Legacy CLI fixtures
remain a known migration task.


## 10:25–10:37 implementation and regression updates
- Owner confirmed `--admin` for repository bootstrap, distinct from
  `--owner` in detached original request recovery (36a3398).
- Foundation 49701732941: Go toolchain and Golden vectors, independent
  Python oracle PASS; PostgreSQL failure was legacy unqualified test
  locator, repaired. 49702004923: real PostgreSQL + TLS + SSH new
  Namespace/Repo-Local fixture PASS including duplicate-name rejection
  and same name in separate namespaces; failed on old global-registry
  setup, not an overall pass.
- 49702466276: real historical checkout, Init/Add Git import, status/diff,
  freeze, detached result/recovery, guarded and ordinary commit, rule
  transitions and historical detail PASS. Failure in scoped denial
  classification from Catalog (fixed in 5eb62e6).
- Independent scenario/permission, approval/lost-ack, optional Agent
  isolation, and succession fixture paths migrated to Repo instances;
  pending their full actual run. The old collection continuous Update
  assertions are replaced by whole clone + independent named operations.
- Added exact known-head check under higher R7 and concurrent/incorrect
  publication confirmations; no capacity/longitudinal run. Standard
  original GitHub CI only. Direct private source sync was not performed.
- Removed inactive old production CLI invocation and hostconfig global
  Registry entry points. Legacy isolated low-level recovery tests remain
  historical regression, not a second client configuration or CLI route.

## 2026-12-16: implementation regression complete; independent Code Review gate

**Verified implementation HEAD:** `6ae5cbb39a3ef6e0c504339be7bdfe7aecfe741a`.
**Actual Foundation CI:** [49705204531](https://github.com/yintaitech/dot/actions/runs/49705204531),
SUCCESS, 6m05s (foundation job 153112026866). Longitudinal job
153114775393 SKIPPED as required; the short runner explicitly recorded
`SCENARIO_S4_LONG NOT_RUN reason=regular_regression`. PR #21 remains Draft.
This is regular implementation regression evidence, not formal capacity
acceptance, deployment approval, or an independent Code Review approval.

Actual results at the verified implementation HEAD:

| Area | Result |
|---|---|
| Go toolchain, linux build, vet, golden vectors | PASS (270 PASS / 38 SKIP log markers, zero FAIL; includes subtests) |
| Independent Python oracle | PASS, golden vectors 23/23 |
| Disposable PostgreSQL/SSH integration Go tests | PASS (89 PASS / 2 SKIP log markers, zero FAIL; includes subtests) |
| Namespace identity, same Repo name in separate namespaces, duplicate name rejection | PASS |
| Empty Repo Clone, Init preserves data, Add, repeated Add, Checkout, individually scoped Update, repository move | PASS |
| Concurrent confirm, exact instance and namespace rejection, independent SQLite schema and bindings | PASS |
| Actual Add CREATED reply loss, original request replay, concurrent Add | PASS: ADD_LOST_RECEIPT, ADD_CONCURRENT |
| Higher verified HEAD includes exact known prior point / rejects replaced prior point | PASS: TestPostgresKnownHeadHigherPrefix |
| Historical pin and bytes, Git import, status/diff, Freeze/review, guarded and ordinary Commit, rules and detached recovery | PASS |
| Repository and Principal administration, P01–P10, independent permission/SSH wire matrix | PASS |
| Independent short S1–S4 scenarios | PASS; S3 200, S4 six windows |
| Independent approval oracle / original lost-ack fault suite | PASS |
| Optional external Agent identity isolation | PASS |
| E4 regular short smoke and short history | PASS, 5 samples / 20 revisions, no scale timing claims |
| Offline Verify, actual Authority succession and independent member Checkout after succession | PASS |

The approved CLI now uses `dot@host:yintaitech/customers.dot` and
`dot admin repository create --name yintaitech/customers --admin PRINCIPAL_ID`.
The `--owner` spelling remains only for original transaction identity in
detached recovery; it is not a Repository creation or Namespace owner role.

The ordinary operating path is repository-local and no longer uses the
global Registry, old collection-wide Update, or legacy standalone CLI.
Historical low-level regression code/results remain traceable. Unpublished
private Clone failures can be discarded without touching a published
instance; Add, Update, Freeze and Commit retain the normal durable intent,
recovery and acceptance contracts. No production data was migrated.

Earlier failed runs described above remain historical evidence; their
issues were corrected and superseded by this actual full regular CI, not
by skipping applicable regression. No real 1k/10k calibration, formal
120k/200k scale acceptance, full 3,000-Revision longitudinal run, E5,
production deployment, or merge was performed or authorized here. Pause
at independent full Code Review.

## 2026-12-16: independent review approved; 1k/10k calibration

Owner approved the fixed implementation after the hosted Foundation pass
[49710119904](https://github.com/yintaitech/dot/actions/runs/49710119904), and
explicitly authorized 1k/10k calibration only. [Calibration report](Repo-Local-calibration.md)
records actual complete 15.439s / 150.072s Clone, first-stage targets PASS,
all-member exact oracles and individual operations PASS, retained earlier
fixture-oracle failure, and GitHub-hosted versus historical TEST comparison
limits. Formal 120k/200k, longitudinal, E5, merge and deployment remain paused.

Owner 12:00 BJT accepted measured 10k performance as satisfying the current
requirement. Scale/performance calibration is CLOSED at 10k; the former 120k
physical / 200k metadata joint acceptance is not required or claimed.
Historical evidence and technical safety bounds are retained. Longitudinal,
E5, merge and production remain independently gated.
