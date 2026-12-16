# Dot · FAQ

> **2026-12-16 · Repo-Local-01 V0.2 (G-RL OPEN).** V0.2: empty Repo Init/Clone, directory Add creates one Strand/Genesis but no business commit; same legal name unique and exactly directory. Checkout existing remote member by name (not implicit Add). dot update customer1 updates only that managed Strand; root no-target update/commit rejected. No durable all-member synchronization. See [current candidate](dd/Repo-Local-01.md). Prior contradictory local-layout/CLI text and old performance results are historical. No implementation or scale authorization.

## Is Dot a database?

No. Dot aims to provide transactional version control for persistent state on top of a mature transactional storage engine. It is not a general-purpose database replacement.

## Is Dot compatible with Git?

Git is widely used for source-code version control; Dot is designed for versioned asset management for AI, with agents as its primary initial use case. Both can serve broader use cases. Git protocol compatibility, distributed offline commits, rebase and branch merge are not goals of the initial design. Dot targets independent Strands and authoritative atomic multi-asset commits within one Strand, with automatic baseline revision and access checks. Applications own external state, business authorization, cross-Strand dependencies and shared business constraints. Dot does not offer a general-purpose condition engine.

## What is a Strand?

A Strand is an independently evolving group of assets within a Repository, with its own revision history and current revision. It is not a branch of another Strand. The name expresses continuity: each accepted change connects to the next in an independent history.

## What is the difference between an Asset Version and a Revision?

An Asset Version identifies the accepted version of one asset. A Revision identifies the accepted overall state of a Strand and determines which asset versions it contains. Unchanged assets keep their existing versions. Snapshots, references, transaction-result queries and integrity verification are capabilities; the product definition does not require separate objects for them.

## Why a command-line interface?

A CLI lets humans, scripts and applications interact through a single versioned contract without a language-specific SDK. Machine-readable output and clear failure semantics are part of that contract.

## Does CLI-only mean there is no server?

No. A CLI can communicate with a trusted remote authority. HD-07 is confirmed: restricted SSH launches the same dot executable in internal serve mode on demand; no permanent Dot daemon or HTTP/RPC service.

## Which storage engine is used?

PostgreSQL is the sole initial engine in HLD V0.2, with asset bytes and metadata in the same transactional database. Review accepts the direction; schema and isolated real PostgreSQL verification are implemented; see the current engineering reports.

## Is Dot available for production use?

Not yet. Dot is a public Apache-2.0 engineering preview; the CLI implementation is under verification, and no stable production release or guarantee is issued.

## How does the initial CLI recognize changes?

The approved V0.9 initial CLI scope uses a complete managed Strand workspace and automatically recognizes additions, modifications and deletions; commit includes all effective changes by default. No user-visible file staging area, file-level add/rm or selective commit. Candidate directory Add is a one-time Strand enrollment, not file selection. Optional .dotignore rules omit untracked files; versioning the root rule file and keeping previously tracked assets tracked are proposed details. Partial checkout, asset-level ACLs, application backend pagination and cross-request continuation are deferred. CLI fixed history reads and bounded authorization-checked streaming remain. Read includes current and historical contents, Write adds commit and own result/resolve, Admin adds in-scope management and other-principal result/resolve. A never-arrived request can be permanently barred via authorized resolve, using the full principal-bound key without fabricating a candidate binding. Ignore-rule changes that include previously ignored files are reported before submission. The owner approved the V0.9 scope on 2026-12-14; V0.7 remains historical.

## Does the `dot` command conflict with Graphviz?

Yes, Graphviz also provides an executable named `dot`. The intended product CLI remains `dot`. Installation must avoid silently replacing an existing executable; a dedicated install directory, controlled runtime PATH or explicit executable path can distinguish the programs. DD will specify detection and deployment guidance. No released executable exists yet.

## How do I import a Git working directory?

Before enrolling a directory using candidate `dot add DIRECTORY`, review all Git exclusions, including nested `.gitignore` files and local excludes. Dot reads only the root `.dotignore`. Translate the patterns explicitly. For example, put these rules on separate lines in that file and adjust them for your project.

```text
**/.git/
**/.git
**/.env
**/*.key
**/*.tmp
```

The first two rules cover Git metadata directories and worktree pointer files at any depth. A bare `*.tmp` matches only the root. Git negation and bracket expressions are unsupported. Existing tracked files remain tracked.

`init`, `freeze` and ordinary `commit` stop with exit 2 and `GIT_IMPORT_REVIEW_REQUIRED` if new Git metadata would enter the scan, or if a new `.gitignore` is encountered without a root `.dotignore`. Creating a rule file cannot prove that every exclusion was migrated. Check `dot status` for unexpected additions and `dot diff` for byte sizes and SHA-256 digests before submitting. Use a clean export if in doubt.

## What does commit submit after freeze?

A plain `dot commit -m MESSAGE` scans the entire workspace again and submits all effective changes directly to the authority, including new files and deletions. There is no separate push. For a reviewed submission, use `dot freeze --format json`. The independent reviewer verifies the frozen assets and computes the full `input_digest` with the exact message and optional context as specified in [DD-02 §6](dd/DD-02-cli-and-ssh.md#6-frozen-input-binding-v2-independent-freeze). Retain the key, authority binding, base and approved digest. Pass that digest to `dot commit -m MESSAGE --expect INPUT_DIGEST`. Supplying the asset digest alone fails. Later edits stay local.

## How do I obtain another customer's assets after initialization? (V0.2 candidate)

Use dot strand list to discover the currently authorized remote members. Then dot checkout customer2 for the exact unique remote name, if not already enrolled and the target is absent or safely empty. dot update customer1 updates only an already managed directory. No command updates all customers or implicitly creates/attaches a new Strand. A definitive Add name conflict releases the original local intent only after verified permanent remote rejection; uncertain requests retain their recovery association.
