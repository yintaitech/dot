# G-HLD · Review and traceability

Version: V0.1 — OPEN
Approved requirement baseline: `e9922c02058adfc086f304a45b44e24c2a65e9f2` · Definition V1.0 / SRS V0.7.

[HLD V0.1](HLD.md) is a design-author candidate. All 40 Must IDs are mapped below, not declared satisfied by implementation. BR-T04/T05 remain retired. The matrix preserves the approved acceptance assertions by reference; detailed design must refine each into deterministic tests, not replace them. No capacity/performance/ROI gate.

| SRS requirement | HLD candidate coverage |
|---|---|
| BR-M01 / AT-M01 | §3 / HD-03 — repository and independent Strand identity |
| BR-M02 / AT-M02 | §3 — stable asset identity, deletion/recreation and path constraints |
| BR-M03 / AT-M03 | §3 — immutable version records |
| BR-M04 / AT-M04 | §3 — per-Strand revision and logical view |
| BR-M05 / AT-M05 | §3, §8 — logical deletion, precise old history |
| BR-M06 / AT-M06 | §2–3, §5 — common opaque bytes and atomic content |
| BR-M07 / AT-M07 | §1–3 — six public concepts only |
| BR-H01 / AT-H01 | §7, §9 — scoped listing |
| BR-H02 / AT-H02 | §3, §7 — exact version bytes |
| BR-H03 / AT-H03 | §3, §7–8 — precise immutable references |
| BR-H04 / AT-H04 | §3, §7 — fixed historical view |
| BR-H05 / AT-H05 | §3, §5 — accepted transaction metadata and history |
| BR-H06 / AT-H06 | §3–4 — historical and pre-acceptance diff |
| BR-H07 / AT-H07 | §7, §9 — bounded pinned continuation |
| BR-T01 / AT-T01 | §1, §4–5 — single authority acceptance |
| BR-T02 / AT-T02 | §4–5 — atomic changes, metadata, result and binding |
| BR-T03 / AT-T03 | §3–5 — baseline check |
| BR-T06 / AT-T06 | §5 — Strand-local serialization |
| BR-T07 / AT-T07 | §5–6 — scoped ID and canonical input |
| BR-T08 / AT-T08 | §6, §8 — read-only query, active resolution and unknown |
| BR-T09 / AT-T09 | §1, §5, §9 — domain and external effects outside Bead |
| BR-T10 / AT-T10 | §1, §5 — single-Strand only |
| BR-W01 / AT-W01 | §4 — ordinary files and trustworthy coverage |
| BR-W02 / AT-W02 | §2–4, §9 — asset-level incremental transfer |
| BR-W03 / AT-W03 | §4–5 — interrupted staging, no partial publication |
| BR-W04 / AT-W04 | §4–6 — frozen candidates, conflict and result recovery |
| BR-A01 / AT-A01 | §5–7 — true identity and scoped grants |
| BR-A02 / AT-A02 | §5–7 — non-disclosing checks |
| BR-A03 / AT-A03 | §5–7 — ordered revoke/accept/resolve and read boundaries |
| BR-A04 / AT-A04 | §1, §9 — CLI sole external contract |
| BR-A05 / AT-A05 | §7, §9 — trusted restricted transport |
| BR-A06 / AT-A06 | §6–7, §9 — machine outcomes and diagnostic separation |
| BR-I01 / AT-I01 | §3, §5, §8 — integrity of content, relationships and results |
| BR-I02 / AT-I02 | §5–6, §8 — transactional crash recovery |
| BR-I03 / AT-I03 | §8 — consistent backup, fencing, verified reopening |
| BR-I04 / AT-I04 | §3, §8 — immutable accepted history, no automatic purge |
| BR-N01 / AT-N01 | §2, §8–10 — supported scope, limits and later verification |
| BR-N02 / AT-N02 | §1, §4, §9–10 — reuse and low coupling |
| BR-N03 / AT-N03 | §1, §3, §10 — domain-neutral model |
| BR-N04 / AT-N04 | §10 — review and later deterministic evidence |

## G-HLD decision review

Review HD-01–08 in HLD, including actual deployment simplicity, transaction boundary, snapshot and identity design, local candidate binding, authorization/terminal races and safe recovery prerequisites. Any unresolved feasibility or correctness conflict remains a blocker; do not silently weaken the SRS. Prefer the simplest credible architecture, defer DD internals, and obtain owner approval of a fixed HLD revision before DD. Engineering implementation or M0 requires separate authorization. Consumer storage DD and companion product deferred.

## Evidence

40/40 IDs mapped by author. No independent review, runtime test, paid test or engineering verification performed. G-HLD OPEN / NOT PASSED.
