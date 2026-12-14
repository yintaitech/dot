# Dot · Naming decision

Date: 2026-12-14
Status: owner selected Dot and `dot`; naming-only change following merged PR #3.
Approved technical baseline: [G-HLD merge](https://github.com/yintaitech/dot/commit/3507a2e4088e0b5a95aa61590e0a64070c382bd8) (Definition V1.1 / SRS V0.9 / HLD V0.3 / Roadmap V0.11).

## Names

| Item | Previous | Current |
|---|---|---|
| Product | Bead | Dot |
| Repository | yintaitech/bead | yintaitech/dot |
| CLI | bead | dot |
| Remote restricted command | bead serve | dot serve |
| Root ignore file | .beadignore | .dotignore |
| Planned workspace metadata directory | not frozen | .dot/ (protected placement and isolation in DD) |
| Deferred companion product | BeadHub | DotHub |
| Future release gate | G-BEAD | G-DOT (same criteria) |

**Every change, connected.**  
**Git for code. Dot for state.**

The name is inspired by Steve Jobs's Connecting the dots. An accepted state change is a point in the history; connecting the points enables a continuous traceable history. The metaphor introduces no new model object. Repository, Strand, Asset, Asset Version, Revision and Transaction remain the six concepts.

## Compatibility and scope

Graphviz already has a `dot` executable. Keep the intended command name; DD must specify explicit executable resolution, collision detection and installation guidance. Do not silently overwrite another tool or rely on an ambiguous PATH for SSH forced commands. No released CLI, protocol or persisted user data exists in this design-only phase; no runtime migration is implied.

Stable requirement identifiers BR-* and acceptance IDs AT-* are preserved (including BR-H07 deferred and BR-T04/T05 retired). Original reviewed SHAs and historical approvals remain immutable; the old product name in pinned historical documents denotes the same project. No change to 39 Must requirements, acceptance semantics, scope, database, SSH transport, roles or recovery architecture. DotHub remains deferred. No implementation, DD execution, engineering tests, publication or deployment authorized by renaming. Consumer repository historical records and integration mappings are not silently rewritten.
