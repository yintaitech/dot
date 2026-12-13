# Bead · Development Roadmap

Version: V0.2 — Draft

Bead is in the design stage. This roadmap describes intended milestones, not a delivery commitment or a claim that capabilities are already implemented.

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

Requirements are derived from real use cases and independently constructed reference scenarios, not a single application schema. Every normative requirement has a stable ID, rationale/source, scope, priority, failure semantics and measurable acceptance criteria. Reference consumers review coverage and compatibility; infrastructure reviewers verify domain neutrality, feasibility and security. G-SRS requires recorded consumer and independent review conclusions, resolution of blockers and approval of a fixed requirements baseline before HLD.

Deliverables:
- `docs/requirements/SRS.md`: normative requirements and non-goals.
- `docs/requirements/reference-scenarios.md`: reproducible scenarios and failure cases.
- `docs/requirements/traceability.md`: generic requirement-to-test coverage.
- `docs/reviews/G-SRS.md`: review outcome and baseline, with only information suitable for the project audience.

Reference application-specific coordination and private source materials are maintained outside the public documentation set. Public-facing examples and evidence use non-sensitive synthetic data.

## 3. Engineering evidence

Verify exact historical references and snapshots; atomic effects and independent version domains; conditional commit and conflicts; idempotency and ambiguous outcomes; incremental transfer; authorization and isolation; interruption, crash, backup and restore; performance and long-term growth. Define workloads and thresholds before evaluating results. Distinguish measured results from expectations.

## 4. Release and integration

Release requires a documented CLI and protocol compatibility contract, verified build and installation instructions, security and recovery guidance, known limitations, and reproducible acceptance evidence. Integration should depend on verified capabilities rather than predicted ones. Changes to contracts are reviewed and versioned; no claim of production readiness before applicable acceptance.

See [system definition](../DEFINITION.md), [use cases](USE_CASES.md), and [FAQ](FAQ.md).
