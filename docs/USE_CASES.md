# Bead · Reference Use Cases

These are illustrative, synthetic validation scenarios, not product restrictions or existing integrations. The primary audience is agent, harness and continual-learning system developers.

## Primary scenario: evolving agent workspace

An agent uses a Repository with independent Strands to organize evolving assets. It reads ordinary local files, updates a set of knowledge or state assets, and hands proposed changes to a trusted accepting process. A single accepted transaction preserves the changed assets within a Strand and any supplied provenance. Later, a separate evaluator retrieves the exact prior states and changes, associates them with supplied evidence or outcomes, and uses them for evaluation or learning. No separate application-specific history table is required for accepted asset versions.

Acceptance should demonstrate a minimal current-state-only application integration, precise historical reconstruction, incremental retrieval and safe failure handling. Unaccepted intermediate edits are not authoritative history; missing semantic reasons or outcomes cannot be inferred from diffs alone.

## Additional reference scenarios

| Scenario | Capabilities | Representative negative tests |
|---|---|---|
| Long-lived application state | Multiple independent Strands; atomic multi-asset updates within one Strand; automatic baseline and Bead access checks | Stale revision; Bead permission revocation races with commit; duplicate request; lost reply and result lookup |
| Agent memory | Revisions of knowledge, exact evidence references, independently evolving memory Strands | Stale references, competing revisions, loss of history after archival |
| Knowledge collections | Content reuse, immutable snapshots, incremental checkout, diff | Interrupted transfer, stale cache, unauthorized digest lookup, historical deletion markers |

Each scenario must be expressed using the same generic storage primitives. Application-specific semantics, external state coordination and shared business constraints remain with the application; control information may be stored as ordinary assets without Bead interpreting it. Detailed fixtures and test acceptance criteria belong to the requirements and verification stages.
