# Dot · Development Roadmap

Version: V0.11 — Approved initial CLI direction

Dot is in the design stage. This roadmap describes intended milestones, not a delivery commitment or a claim that capabilities are already implemented.

## 0. Project governance: public, Apache-2.0

Dot is an open-source infrastructure project under [Apache-2.0](../LICENSE), independent of any consuming application's domain model and deployment vendor. Public source status does not mean production readiness or a released artifact.

- Keep consumer-specific source materials, requirements mappings, internal approvals and deployment/vendor runbooks outside this repository. Preserve generic requirements and independent reference scenarios.
- Maintain dependency licenses and third-party notices, source provenance and contribution authorization. Never commit credentials, real customer data, private endpoint details or secrets.
- Consumer and infrastructure deployment qualification are distinct from PoC; verify actual PostgreSQL, not an assumed cloud provider.
- Release/version records follow a verified baseline and independent review. Deletion from the current tree alone is not history sanitization.

## 1. Milestones

| Stage | Deliverables | Exit criteria |
|---|---|---|
| Definition | System definition | Mission, scope, guarantees and boundaries reviewed |
| Requirements | SRS, reference scenarios, traceability and review records | G-SRS: requirements coverage, feasibility and consumer review completed |
| HLD | Logical model, transaction and version architecture, trust/deployment model | Key decisions and feasibility reviewed |
| DD | CLI, remote protocol, persistence, concurrency, recovery and test specifications | Detailed design and independent review completed |
| PoC | Deterministic core prototype | Core positive and negative tests passed |
| Verification | Reproducible engineering evidence | History, atomicity, concurrency, authorization, recovery, backup and scale tested |
| Release | Stable contract, implementation, documentation and known limitations | G-DOT: release criteria and independent verification satisfied |
| Integration | Reference integration and compatibility evidence | G-INTEGRATION: integration requirements and regression tests satisfied |

Milestones are evidence-based. A design review is not proof of implementation correctness. A failed gate returns the work to the appropriate earlier stage.

## 2. Requirements and review

Requirements are derived from real use cases and independently constructed reference scenarios, not a single application schema. Every normative requirement has a stable ID, rationale/source, scope, priority, failure semantics and measurable acceptance criteria. The reference application and independent synthetic scenarios establish consumer coverage and compatibility; infrastructure reviewers verify domain neutrality, feasibility and security. G-SRS requires recorded consumer and independent review conclusions, resolution of blockers and explicit project-owner approval of a fixed requirements baseline before HLD. The primary reference application has its own backend; generic authorized listing, exact historical read and diff requirements remain in scope. The independent companion product is deferred and neither its brief nor its review, implementation or deployment is a gate prerequisite.

### Product priorities

The product focus is versioned asset management for AI; the primary reference audience is developers of AI agents, agent harnesses and continual-learning systems. The core primitives remain general-purpose. Prioritize a natural local-file workflow, complete history of accepted changes, minimal changes to current-state domain models, a simple trusted commit path, and efficient extraction and reconstruction of historical states. These priorities do not introduce application-specific primitives or weaken transaction and authorization guarantees.

The SRS must preserve the six-concept product model (Repository, Strand, Asset, Asset Version, Revision and Transaction) as the user-facing baseline. Specify content access, change tracking, snapshots, precise references, single-Strand atomic acceptance with automatic baseline, access and integrity checks, durable transaction-result queries and integrity verification as capabilities with testable guarantees. Evaluate whether additional internal concepts or structures are necessary without presupposing separate Content, Change, Snapshot, Reference, Control State, Receipt or Proof objects. Keep external state coordination, cross-Strand business dependencies and shared business constraints with applications. Do not introduce a general-purpose condition engine or cross-Strand asset write transactions. The SRS must distinguish accepted transactions from intermediate edits, and define how application-supplied provenance, reasons, evidence and outcomes can be preserved and retrieved. Learning itself remains outside Dot. Review reusable versioned-asset infrastructure and low-coupling application boundaries across reference scenarios. Quantitative performance and integration-cost comparisons are optional later work, not G-SRS conditions. Prioritize many small versioned assets, ordinary files and asset-level incremental transfer; defer huge-file chunking, byte-level deltas, dedicated immutable/non-versioned asset storage, offline multi-master collaboration and automatic branch merge. Joint consumer design may simplify legacy mechanisms; require traceable disposition, not automatic inheritance of old implementation contracts.

Deliverables:
- `docs/requirements/SRS.md`: normative requirements and non-goals.
- `docs/requirements/reference-scenarios.md`: reproducible scenarios and failure cases.
- `docs/requirements/traceability.md`: generic requirement-to-test coverage.
- `docs/reviews/G-SRS.md`: review outcome and baseline, with only information suitable for the project audience.

Reference application-specific coordination and private source materials are maintained outside the public documentation set. Public-facing examples and evidence use non-sensitive synthetic data.

## 3. Companion product: DotHub (deferred)

DotHub remains an independent planned product for general-purpose asset browsing and potential future hosted use. Its existing definition and requirements brief may inform future work but are not part of Dot's initial G-SRS, release, or reference integration gates. The primary reference application uses its own business backend and privately deployed Dot. Generic authorized discovery, exact historical reads, snapshots, diff and bounded streaming CLI output remain; backend pagination/continuation is deferred in the V0.9 candidate and must be assessed at later consumer integration; no DotHub-specific preview service, Web/API, collaboration or hosted platform requirements. Future DotHub work requires separate approval and must respect effective authorization and the supported CLI without a second storage authority.

## 4. Engineering evidence

Verify exact historical references and snapshots; atomic effects and independent Strands; single-Strand atomic commit, automatic baseline checks and conflicts; durable transaction-result queries, idempotency and ambiguous outcomes; integrity verification; incremental transfer; authorization and isolation; interruption, crash, backup and restore; performance and long-term growth. Verify low-friction integration and reproducible historical data extraction for downstream evaluation and learning without adding application-specific history models. If quantitative evaluation is needed later, define workloads and thresholds before evaluating results; no fixed numeric threshold is required for architecture review. Distinguish measured results from expectations.

## 5. Release and integration

Release requires a documented CLI and protocol compatibility contract, verified build and installation instructions, security and recovery guidance, known limitations, and reproducible acceptance evidence. Integration should depend on verified capabilities rather than predicted ones. Changes to contracts are reviewed and versioned; no claim of production readiness before applicable acceptance.

See [system definition](../DEFINITION.md), [use cases](USE_CASES.md), and [FAQ](FAQ.md).

## G-SRS owner decision (2026-12-14)

Definition V1.0 and SRS V0.7 approved; enter HLD design only. No implementation, paid testing or production authorization. Numeric capacity, performance and cost targets are not architecture gate conditions. Prior pending language is historical.

## HLD V0.3 scope-change candidate

HD-07 confirmed restricted SSH on-demand serve; PostgreSQL sole initial engine recommended and accepted in review. Complete Strand workspaces, automatic all-effective-change commit with .dotignore, no user-visible staging/add/rm or selective commit, asset-level incremental bytes, inheriting Strand Read/Write/Admin and CLI current/history reads. Request identity includes trusted principal; result read-only and resolve can establish a never-arrived terminal barrier; ignore-rule expansion reported before send. No partial workspaces, asset-level ACL, backend browsing/pagination or resident Dot service. SRS V0.9 scope delta approved by owner on 2026-12-14; H07 deferred, original V0.7 preserved. Consumer integration planning must explicitly revisit deferred capabilities. G-HLD PASSED; DD planning may follow. No coding authorization.

Naming note: G-DOT is the renamed future G-BEAD release gate; no gate criteria change. DotHub (formerly BeadHub) remains deferred. See [naming decision](NAME.md).

## Registry and Repo scale follow-up (2026-12-15; design candidate)

PR17–19 repository authorization, collection sync and host principal administration merged. The owner requested support beyond 100,000 customers. See [Registry Scale-01](dd/Registry-Scale-01.md): proposed SQLite client metadata directory, clean v2 initialization without migration, 120,000 physical-workspace acceptance candidate and 200,000 metadata-only boundary; remote complete catalogue and bulk/incremental transfer remain separately gated Repo Scale-02. PR20 code, independent review and Foundation complete; merged `d9a7f56`. [Repo Scale-02](dd/Repo-Scale-02.md) is the next independent design candidate: set-oriented complete catalog, bounded read-only snapshot batches and usable large collection output. Both implementation reviews precede coordinated scale acceptance including actual writer contention, 120k physical and remote workspaces, and 200k metadata boundary. E5 and production remain separately gated; no measured 120k capacity claim.

## Repository architecture change (2026-12-16)

[Repo-Local-01 V0.3](dd/Repo-Local-01.md) is the current final G-RL targeted re-review candidate; V0.2 scope retained, three local corrections only. Only initial whole clone, then explicit named Checkout and single-strand Update/Commit. Local independent .dot, no global Registry/catalog refresh, unique legal name directly mapped; Add terminal receipt. Original Repo-Scale-02 remote code and measured data retained, prior local scope superseded. PR21 Draft. Repo-Local-02/-03, regression/calibration separately authorized; formal 120k/200k, E5 and production paused.

### Repo-Local scale decision (2026-12-16 12:00 BJT)

Independent implementation review and Foundation passed; [actual 1k/10k calibration](engineering/Repo-Local-calibration.md) passed at 15.439s/150.072s respectively. Owner accepts 10k as satisfying current performance requirements, closes the scale/performance gate, and cancels the former 120k physical/joint 200k metadata acceptance for this milestone. Existing bounds and historical data retained; no capacity claim beyond tested 10k. PR #21 remains Draft until separately approved for merge; longitudinal/E5/deployment separately gated.

### E5 entry (2026-12-16 12:06 BJT)

Owner authorized PR #21 merge and start E5. Merged at `2427c21`; initial scale/performance gate closed at accepted 10k. [E5](engineering/E5.md) OPEN: first disposable local whole-database backup/restore, continuous and controlled-loss recovery engineering evidence, then actual PostgreSQL profile/reconnect and 39-Must independent verification. Vendor-specific infrastructure qualification belongs to deployment. No larger scale rerun or production release.

### Independent Authority Remote Management (ARM-01)

Owner requested an independently deployed management client via CLI/SSH (no host Shell/DB access or UI-side privileged helper). [ARM-01 V0.2](dd/ARM-01-authority-remote-management.md) is a separate joint design-re-review candidate: Authority Admin qualification, restricted management lane, namespace/repository/principal/key administration and public authorized catalog. ARM-01A design revision may proceed alongside E5.3D; B/C implementation and D actual joint verification require E5.3D completion and subsequent approval. E5.4 final engineering acceptance follows ARM; the 39 existing Must and G-DOT remain separately gated; no production change or new release commitment.

## E6 — final G-DOT closure (2026-12-17)

Owner approved [E6.0 V0.2](engineering/E6.0-closure-scope.md) and authorized E6.1. Software and deployment acceptance separated, R01–R04 retained, first release scope Core + ARM B/C (gated C3). Five closure batches E6.1–E6.5, feature freeze, existing 10k performance decision unchanged. G-DOT OPEN, Core 26 candidate PASS / 13 PARTIAL and ARM 11 scoped pass / 7 PARTIAL; no formal release or production approval.
