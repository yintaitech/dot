# Bead

**Every change, connected.**

Versioned Asset Management for AI Agents.

Bead is a proposed versioned asset management system for AI agents, built on general-purpose transactional version control (TVCS) for persistent state. Its goal is to give evolving systems a continuous, traceable history without burdening application design with bespoke history infrastructure.

## Why Bead?

AI agents constantly change their knowledge, memory, files and application state. Those changes can provide valuable evidence for evaluation, improvement and continual learning. Yet preserving them often requires developers to design separate history tables, change logs, version references and recovery mechanisms.

Bead aims to make history a native property of managed state. Applications can focus on their current state and domain logic, while Bead handles the history of accepted changes.

**Focus on the present. Preserve the past. Learn for the future.**

## Who is Bead for?

Bead is designed first for AI agent, agent harness and continual-learning system developers. Its core primitives remain general-purpose and can support other evolving systems without application-specific extensions.

## Design goals

- Natural file-based workspaces and a low-friction integration path through a unified `bead` CLI.
- Repositories for unified asset management, independent Strands for evolving asset groups, and stable asset identities.
- Unified management of structured data, ordinary files and large binary assets.
- Atomic state transitions, including related control state.
- Immutable, traceable accepted history and precise historical references.
- Consistent snapshots, change queries and incremental storage and transfer.

Bead is intended to capture changes at explicit accepted transaction boundaries, not every intermediate filesystem write. Applications retain responsibility for deciding what to accept and recording any evidence, rationale or outcomes needed for learning. Bead supplies history, not the learning algorithm.

## Core concepts

A Repository contains one or more Strands. A Strand manages a group of assets with its own continuous revision history. A Transaction atomically accepts changes; a Revision identifies an accepted state of a Strand. The name Strand reflects the idea of stringing accepted changes together like beads.

## Project status

Bead is in the design stage. There is no released implementation, installation procedure or production guarantee yet.

## Documentation

- [System definition](DEFINITION.md) — mission, principles, capabilities and scope.
- [Development roadmap](docs/ROADMAP.md) — milestones and review criteria.
- [Reference use cases](docs/USE_CASES.md) — illustrative scenarios.
- [FAQ](docs/FAQ.md) — design scope and architecture questions.

Bead is currently a private project, developed with the technical discipline of an independent open-source-ready infrastructure project. No open-source license has been granted; public release and licensing require a separate decision.
