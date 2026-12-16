# Dot

> **2026-12-16 · Repo-Local-01 V0.3 (implementation Draft).** Current candidate: dot init dot@host:yintaitech/customers.dot; dot add customer1; dot commit customer1 -m 'Initial customer data'. Or dot clone dot@host:yintaitech/customers.dot once, dot strand list, dot checkout customer2, dot update customer1, dot commit customer1. Zero Strand legal, same legal name unique per repo and equals directory, .dot local. No whole-Repo Update/batch writes. Implementation, independent review and regular regression completed; not released. See [current candidate](docs/dd/Repo-Local-01.md). Prior contradictory local-layout/CLI text and old performance results are historical. [Actual 1k/10k Clone calibration](docs/engineering/Repo-Local-calibration.md) passed; owner accepts 10k performance and cancels 120k scale testing for this milestone. No 120k/200k capacity claim. Long acceptance and deployment remain separately gated.

**Git for code. Dot for state.**

The name is inspired by Steve Jobs’s idea of “connecting the dots”: an accepted change is a point in the history of state, and Dot connects those points into a continuous, trustworthy history. This is a brand metaphor, not a seventh core concept.

**Every change, connected.**

Asset Management for AI.

Dot is a proposed versioned asset management system for AI, built on general-purpose transactional version control (TVCS) for persistent state. Its goal is to give evolving systems a continuous, traceable history without burdening application design with bespoke history infrastructure.

## Why Dot?

AI agents constantly change their knowledge, memory, files and application state. Those changes can provide valuable evidence for evaluation, improvement and continual learning. Yet preserving them often requires developers to design separate history tables, change logs, version references and recovery mechanisms.

Dot aims to make history a native property of managed state. Applications can focus on their current state and domain logic, while Dot handles the history of accepted changes.

**Focus on the present. Preserve the past. Learn for the future.**

## Who is Dot for?

Dot is designed first for AI agent, agent harness and continual-learning system developers. Its core primitives remain general-purpose and can support other evolving systems without application-specific extensions.

## Design goals

- Natural file-based workspaces and a low-friction integration path through a unified `dot` CLI.
- Repositories for unified asset management, independent Strands for evolving asset groups, and stable asset identities.
- Unified version control for structured data, text and ordinary files within supported size limits. Unversioned facts, append-only logs and runtime databases remain outside Dot; specialized huge-file optimization is deferred.
- Atomic multi-asset commits within one Strand, with automatic baseline revision, access and integrity checks.
- Immutable, traceable accepted history and precise historical references.
- Consistent snapshots, change queries and incremental storage and transfer.

Dot is intended to capture changes at explicit accepted transaction boundaries, not every intermediate filesystem write. Applications retain responsibility for business authorization, external state, cross-Strand dependencies and shared business constraints, deciding what to accept and recording any evidence, rationale or outcomes needed for learning. No general-purpose condition engine or separate control-state model is required. Dot supplies history, not the learning algorithm.

## Core concepts

A **Repository** organizes assets into independent **Strands**. An **Asset** has a stable identity; an **Asset Version** represents one accepted version of that asset. A **Transaction** atomically accepts changes; a **Revision** identifies the accepted overall state of a Strand. Unchanged assets retain their existing versions. A Strand connects accepted changes into one continuous, traceable history.

These six concepts define the minimal product model. Snapshots, precise references, change tracking, atomic transactions, transaction-result queries and integrity verification are capabilities, not mandatory separate objects.

## Project status

Dot is in the design stage. There is no released implementation, installation procedure or production guarantee yet.

## Documentation

- [System definition](DEFINITION.md) — mission, principles, capabilities and scope.
- [Development roadmap](docs/ROADMAP.md) — milestones and review criteria.
- [Reference use cases](docs/USE_CASES.md) — illustrative scenarios.
- [FAQ](docs/FAQ.md) — design scope and architecture questions.

Dot is currently a private project, developed with the technical discipline of an independent open-source-ready infrastructure project. No open-source license has been granted; public release and licensing require a separate decision.

## Name and CLI

Dot uses `dot` as its planned CLI and `.dotignore` for workspace exclusions. The planned internal workspace metadata name is `.dot/`; actual protected storage placement and isolation remain DD decisions. Graphviz already uses a `dot` executable: deployment and installation must avoid silently replacing or shadowing it, e.g. use an isolated install directory or explicit executable path. See [naming decision](docs/NAME.md). No CLI has been released.
