# Bead · Development Roadmap

Version: V0.9 — Review candidate

Bead is in the design stage. This roadmap describes intended milestones, not a delivery commitment or a claim that capabilities are already implemented.

## 0. Project governance: private first, open-source ready

Bead remains private. Its product definition, interfaces, architecture, tests and documentation are developed independently of any consuming application's domain model. This is a technical design standard, not a commitment to open-source publication.

- Do not add an open-source license or publish source code without a separate explicit decision. Apache-2.0 may be evaluated later; it is not selected.
- Keep consumer-specific source materials, requirements mappings, internal approvals and joint review records in the corresponding private project repository or approved private tracker. Preserve the G-SRS consumer-review gate; separation does not waive any agreed consumer-specific acceptance requirement.
- Establish actual ownership and contributor authorization; track third-party dependencies, license compatibility and required notices from the moment they are introduced.
- Defer public contribution policies, community governance, public vulnerability-disclosure channels, issue templates, discussions and public websites until needed. Internal security handling and secure engineering remain required; maintain necessary third-party notices.
- Introduce CI and automated testing during implementation, CLI documentation during detailed design, and release/version records and changelog with the first engineering release. Avoid speculative scaffolding or empty placeholder documents.
- Consider public release only by separate decision after a verified stable baseline and reference integration. Before any publication, review ownership, dependency obligations, license choice, repository contents and history (including branches, tags, pull requests, issues and CI logs) for private information. Deletion from the current tree alone is not history sanitization.

## 1. Milestones

| Stage | Deliverables | Exit criteria |
|---|---|---|
| Definition | System definition | Mission, scope, guarantees and boundaries reviewed |
| Requirements | SRS, reference scenarios, traceability and review records | G-SRS: requirements coverage, feasibility and consumer review completed |
| HLD | Logical model, transaction and version architecture, trust/deployment model | Key decisions and feasibility reviewed |
| DD | CLI, remote protocol, persistence, concurrency, recovery and test specifications | Detailed design and independent review completed |
| PoC | Deterministic core prototype | Core positive and negative tests passed |
| Verification | Reproducible engineering evidence | History, atomicity, concurrency, authorization, recovery, backup and scale tested |
| Release | Stable contract, implementation, documentation and known limitations | G-BEAD: release criteria and independent verification satisfied |
| Integration | Reference integration and compatibility evidence | G-INTEGRATION: integration requirements and regression tests satisfied |

Milestones are evidence-based. A design review is not proof of implementation correctness. A failed gate returns the work to the appropriate earlier stage.

## 2. Requirements and review

Requirements are derived from real use cases and independently constructed reference scenarios, not a single application schema. Every normative requirement has a stable ID, rationale/source, scope, priority, failure semantics and measurable acceptance criteria. Reference application consumers and the planned BeadHub consumer review coverage and compatibility from their distinct perspectives; infrastructure reviewers verify domain neutrality, feasibility and security. G-SRS requires recorded consumer and independent review conclusions, resolution of blockers and explicit project-owner approval of a fixed requirements baseline before HLD. BeadHub contributes a product-level read/use-case requirements brief; its implementation is not a prerequisite for G-SRS.

### Product priorities

The product focus is versioned asset management for AI; the primary reference audience is developers of AI agents, agent harnesses and continual-learning systems. The core primitives remain general-purpose. Prioritize a natural local-file workflow, complete history of accepted changes, minimal changes to current-state domain models, a simple trusted commit path, and efficient extraction and reconstruction of historical states. These priorities do not introduce application-specific primitives or weaken transaction and authorization guarantees.

The SRS must preserve the six-concept product model (Repository, Strand, Asset, Asset Version, Revision and Transaction) as the user-facing baseline. Specify content access, change tracking, snapshots, precise references, single-Strand atomic acceptance with automatic baseline, access and integrity checks, durable transaction-result queries and integrity verification as capabilities with testable guarantees. Evaluate whether additional internal concepts or structures are necessary without presupposing separate Content, Change, Snapshot, Reference, Control State, Receipt or Proof objects. Keep external state coordination, cross-Strand business dependencies and shared business constraints with applications. Do not introduce a general-purpose condition engine or cross-Strand asset write transactions. The SRS must distinguish accepted transactions from intermediate edits, and define how application-supplied provenance, reasons, evidence and outcomes can be preserved and retrieved. Learning itself remains outside Bead. Use a current-state-only reference application to establish measurable integration complexity and compare it with the Bead-backed design. Predefine acceptance criteria for integration effort, additional application state, CLI calls, historical retrieval cost and failure handling. Prioritize many small versioned assets, ordinary files and asset-level incremental transfer; defer huge-file chunking, byte-level deltas, dedicated immutable/non-versioned asset storage, offline multi-master collaboration and automatic branch merge. Joint consumer design may simplify legacy mechanisms; require traceable disposition, not automatic inheritance of old implementation contracts.

Deliverables:
- `docs/requirements/SRS.md`: normative requirements and non-goals.
- `docs/requirements/reference-scenarios.md`: reproducible scenarios and failure cases.
- `docs/requirements/traceability.md`: generic requirement-to-test coverage.
- `docs/reviews/G-SRS.md`: review outcome and baseline, with only information suitable for the project audience.

Reference application-specific coordination and private source materials are maintained outside the public documentation set. Public-facing examples and evidence use non-sensitive synthetic data.

## 3. Companion product: BeadHub

BeadHub is a planned independent product built on Bead, providing a general-purpose interface for browsing and managing versioned assets and a potential future managed hosting service. It is a consumer of Bead, not a component of Bead's system definition or an alternative storage authority. Bead remains independently usable through its CLI.

| Stage | Planned BeadHub work |
|---|---|
| Bead Definition | Record the separate product direction and boundary; no implementation |
| Bead Requirements | Provide a consumer requirements brief for authorized asset discovery, Repository/Strand browsing, current and exact historical content, transactions, revisions, snapshots, change queries, pagination and file preview/download needs; review with other reference consumers at G-SRS |
| Bead HLD/DD | Review proposed Bead CLI contracts for usability, authorization and stable read semantics; no requirement to build a web service into Bead |
| Bead PoC/Verification/Release | Use verified core capabilities and compatibility evidence to decide readiness; no reliance on unproven guarantees |
| Reference integration | Subject to separate approval, develop and verify a minimal read-only BeadHub against a verified Bead contract, then validate it with a real reference application |
| Future | Evaluate managed hosting and commercial service separately; no SaaS, billing or public launch commitment |

The initial product scope is an authorized, read-only generic asset browser: Repository and Strand navigation, asset content, exact revisions, transaction history, snapshots, change comparison, and common file preview or download. BeadHub may provide its own web interface and backend, but consumes Bead through the supported CLI contract, not through direct access to internal persistence. It must preserve the end user's effective authorized scope for current and historical content, references, metadata and downloads. It is not a privileged bypass. It does not interpret application-specific semantics, perform business approvals, or directly edit authoritative application state. No second authoritative asset store is introduced.

Read capability requests are evaluated as general-purpose requirements at G-SRS; specific UI behavior, pagination strategy, preview support and performance thresholds belong to later product requirements and design. BeadHub has a separate definition, requirements, design, implementation authorization and acceptance; this roadmap records only the dependency and coordination plan. Bead's release criteria do not depend on delivering BeadHub.

## 4. Engineering evidence

Verify exact historical references and snapshots; atomic effects and independent Strands; single-Strand atomic commit, automatic baseline checks and conflicts; durable transaction-result queries, idempotency and ambiguous outcomes; integrity verification; incremental transfer; authorization and isolation; interruption, crash, backup and restore; performance and long-term growth. Verify low-friction integration and reproducible historical data extraction for downstream evaluation and learning without adding application-specific history models. Define workloads and thresholds before evaluating results. Distinguish measured results from expectations.

## 5. Release and integration

Release requires a documented CLI and protocol compatibility contract, verified build and installation instructions, security and recovery guidance, known limitations, and reproducible acceptance evidence. Integration should depend on verified capabilities rather than predicted ones. Changes to contracts are reviewed and versioned; no claim of production readiness before applicable acceptance.

See [system definition](../DEFINITION.md), [use cases](USE_CASES.md), and [FAQ](FAQ.md).
