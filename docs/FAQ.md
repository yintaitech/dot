# Bead · FAQ

## Is Bead a database?

No. Bead aims to provide transactional version control for persistent state on top of a mature transactional storage engine. It is not a general-purpose database replacement.

## Is Bead compatible with Git?

Git is widely used for source-code version control; Bead is designed for versioned asset management for AI, with agents as its primary initial use case. Both can serve broader use cases. Git protocol compatibility, distributed offline commits, rebase and branch merge are not goals of the initial design. Bead targets independent Strands and authoritative atomic multi-asset commits within one Strand, with automatic baseline revision and access checks. Applications own external state, business authorization, cross-Strand dependencies and shared business constraints. Bead does not offer a general-purpose condition engine.

## What is a Strand?

A Strand is an independently evolving group of assets within a Repository, with its own revision history and current revision. It is not a branch of another Strand. The name evokes a string of beads: each accepted change becomes part of a continuous history.

## What is the difference between an Asset Version and a Revision?

An Asset Version identifies the accepted version of one asset. A Revision identifies the accepted overall state of a Strand and determines which asset versions it contains. Unchanged assets keep their existing versions. Snapshots, references, transaction-result queries and integrity verification are capabilities; the product definition does not require separate objects for them.

## Why a command-line interface?

A CLI lets humans, scripts and applications interact through a single versioned contract without a language-specific SDK. Machine-readable output and clear failure semantics are part of that contract.

## Does CLI-only mean there is no server?

No. A CLI can communicate with a trusted remote authority. SSH and on-demand remote execution are architecture candidates, not finalized implementation decisions.

## Which storage engine is used?

PostgreSQL is the preferred initial candidate for evaluation. The concrete storage engine, transaction design and remote protocol are decided through architecture review and engineering verification.

## Is Bead available for production use?

Not yet. Bead is in design; there is no released implementation or verified production guarantee.
