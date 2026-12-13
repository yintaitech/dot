# Bead · Reference Use Cases

These are illustrative, synthetic validation scenarios, not product restrictions or existing integrations.

| Scenario | Capabilities | Representative negative tests |
|---|---|---|
| Long-lived application state | Multiple independent version domains; atomically update assets and related control state; shared uniqueness constraints | Cancellation or permission change races with commit; duplicate request; lost reply |
| Agent memory | Revisions of knowledge, exact evidence references, independently evolving memory domains | Stale references, competing revisions, loss of history after archival |
| Knowledge collections | Content reuse, immutable snapshots, incremental checkout, diff | Interrupted transfer, stale cache, unauthorized digest lookup, historical deletion markers |

Each scenario must be expressed using the same generic storage primitives. Application-specific semantics remain with the application. Detailed fixtures and test acceptance criteria belong to the requirements and verification stages.
