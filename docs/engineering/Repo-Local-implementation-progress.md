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
