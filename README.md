# Bead

**Every change, connected.**

Asset Management for AI.

Bead is a proposed versioned asset management system for AI, built on general-purpose transactional version control (TVCS) for persistent state. Its goal is to give evolving systems a continuous, traceable history without burdening application design with bespoke history infrastructure.

## Why Bead?

AI agents constantly change their knowledge, memory, files and application state. Those changes can provide valuable evidence for evaluation, improvement and continual learning. Yet preserving them often requires developers to design separate history tables, change logs, version references and recovery mechanisms.

Bead aims to make history a native property of managed state. Applications can focus on their current state and domain logic, while Bead handles the history of accepted changes.

**Focus on the present. Preserve the past. Learn for the future.**

## Who is Bead for?

Bead is designed first for AI agent, agent harness and continual-learning system developers. Its core primitives remain general-purpose and can support other evolving systems without application-specific extensions.

## Design goals

- Natural file-based workspaces and a low-friction integration path through a unified `bead` CLI.
- Repositories for unified asset management, independent Strands for evolving asset groups, and stable asset identities.
- Unified version control for structured data, text and ordinary files within supported size limits. Unversioned facts, append-only logs and runtime databases remain outside Bead; specialized huge-file optimization is deferred.
- Atomic multi-asset commits within one Strand, with automatic baseline revision, access and integrity checks.
- Immutable, traceable accepted history and precise historical references.
- Consistent snapshots, change queries and incremental storage and transfer.

Bead is intended to capture changes at explicit accepted transaction boundaries, not every intermediate filesystem write. Applications retain responsibility for business authorization, external state, cross-Strand dependencies and shared business constraints, deciding what to accept and recording any evidence, rationale or outcomes needed for learning. No general-purpose condition engine or separate control-state model is required. Bead supplies history, not the learning algorithm.

## Core concepts

A **Repository** organizes assets into independent **Strands**. An **Asset** has a stable identity; an **Asset Version** represents one accepted version of that asset. A **Transaction** atomically accepts changes; a **Revision** identifies the accepted overall state of a Strand. Unchanged assets retain their existing versions. The name Strand reflects the idea of stringing accepted changes together like beads.

These six concepts define the minimal product model. Snapshots, precise references, change tracking, atomic transactions, transaction-result queries and integrity verification are capabilities, not mandatory separate objects.

## Project status

Bead is in the design stage. There is no released implementation, installation procedure or production guarantee yet.

## Documentation

- [System definition](DEFINITION.md) — mission, principles, capabilities and scope.
- [Development roadmap](docs/ROADMAP.md) — milestones and review criteria.
- [Reference use cases](docs/USE_CASES.md) — illustrative scenarios.
- [FAQ](docs/FAQ.md) — design scope and architecture questions.

Bead is currently a private project, developed with the technical discipline of an independent open-source-ready infrastructure project. No open-source license has been granted; public release and licensing require a separate decision.
