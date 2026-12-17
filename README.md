# Dot

> **Engineering preview · Apache-2.0.** Core Repository-local implementation and independent review have passed, with 1k/10k [Clone calibration](docs/engineering/Repo-Local-calibration.md) and regular PG/SSH/ext4 regression. E5 recovery verification is in progress. No stable release, production guarantee, or capacity claim beyond the tested workload.

**Git for code. Dot for state.**

The name is inspired by Steve Jobs’s idea of “connecting the dots”: an accepted change is a point in the history of state, and Dot connects those points into a continuous, trustworthy history. This is a brand metaphor, not a seventh core concept.

**Every change, connected.**

Asset Management for AI.

Dot is an open-source versioned asset management system for AI, built on general-purpose transactional version control (TVCS) for persistent state. Its goal is to give evolving systems a continuous, traceable history without burdening application design with bespoke history infrastructure.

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

Dot is in active engineering and verification. The CLI implementation is available for development on supported Linux systems; there is no stable release or production guarantee yet. The authority uses PostgreSQL 17 and restricted OpenSSH; provider-specific database deployment is not part of Dot.

## Build and basic CLI workflow

Current development target: Linux amd64, Go 1.26 (CI pins the exact toolchain), PostgreSQL 17 and OpenSSH for remote authority operation. Build without overwriting any installed Graphviz command:

```sh
CGO_ENABLED=0 go build -trimpath -o bin/dot ./cmd/dot
./bin/dot --version
./bin/dot --help
```

Run `dot`, `dot --help`, or `dot -h` for a command overview. Use `dot <command> -h` or `dot <command> --help` for its own usage and options (including nested commands, e.g. `dot admin principal key add -h`).

After an administrator has configured an authorized repository and trusted SSH profile, manage one named Strand at a time:

```sh
dot clone dot@host:example/customers.dot
cd customers
dot update customer1
dot commit customer1 -m "Update customer data"
```

By default Dot prints human-readable results. Automation should choose `--format json` or `--format jsonl` where supported, rather than parsing the default text. Human output still includes identifiers needed for recovery and review.

For a new directory in an empty initialized repository, use `dot add customer1` once, then `dot commit customer1 -m "Initial data"`. Add enrolls a Strand; it does not stage individual files or commit data. See the [CLI and SSH contract](docs/dd/DD-02-cli-and-ssh.md), [Repository-local design](docs/dd/Repo-Local-01.md) and [PostgreSQL recovery contract](docs/dd/DD-04-integrity-recovery-and-deployment.md). Use disposable synthetic data during PoC.

## Linux distribution

[Authority container and Linux CLI distribution](packaging/authority/README.md) describes the main preview image and owner-tagged GitHub Release workflow. No stable release is implied.

## Documentation

- [System definition](DEFINITION.md) — mission, principles, capabilities and scope.
- [Development roadmap](docs/ROADMAP.md) — milestones and review criteria.
- [Reference use cases](docs/USE_CASES.md) — illustrative scenarios.
- [FAQ](docs/FAQ.md) — design scope and architecture questions.

Dot is licensed under [Apache-2.0](LICENSE). Dependencies retain their own terms; see [third-party notices](THIRD_PARTY_NOTICES.md). Contributions: [CONTRIBUTING](CONTRIBUTING.md); security issues: [SECURITY](SECURITY.md).

## Name and CLI

Dot uses `dot` as its planned CLI and `.dotignore` for workspace exclusions. Each local Repository contains its own `.dot/` metadata; it must not be treated as a business asset. Graphviz already uses a `dot` executable: deployment and installation must avoid silently replacing or shadowing it, e.g. use an isolated install directory or explicit executable path. See [naming decision](docs/NAME.md). The current CLI is an engineering preview, not a supported stable release.
