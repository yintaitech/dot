# Bead · FAQ

## Is Bead a database?

No. Bead aims to provide transactional version control for persistent state on top of a mature transactional storage engine. It is not a general-purpose database replacement.

## Is Bead compatible with Git?

Git is a useful reference for version control ideas. Git protocol compatibility, distributed offline commits, rebase and branch merge are not goals of the initial design. Bead targets independent version domains, conditional commits, and atomic acceptance of versioned assets together with related control state.

## Why a command-line interface?

A CLI lets humans, scripts and applications interact through a single versioned contract without a language-specific SDK. Machine-readable output and clear failure semantics are part of that contract.

## Does CLI-only mean there is no server?

No. A CLI can communicate with a trusted remote authority. SSH and on-demand remote execution are architecture candidates, not finalized implementation decisions.

## Which storage engine is used?

PostgreSQL is the preferred initial candidate for evaluation. The concrete storage engine, transaction design and remote protocol are decided through architecture review and engineering verification.

## Is Bead available for production use?

Not yet. Bead is in design; there is no released implementation or verified production guarantee.
