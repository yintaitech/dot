# G-HLD · Review and traceability

Version: V1.0 — PASSED
Approved design: Definition V1.1 / SRS V0.9 / HLD V0.3. Reviewed SHA `a6f4b1cfbc2eaf5027b8453dea9c485486a21997`. Prior baseline `e9922c02058adfc086f304a45b44e24c2a65e9f2` · Definition V1.0 / SRS V0.7 retained for history.

[HLD V0.3](HLD.md) and SRS V0.9 are owner-approved design baselines. Original 40 IDs tracked: 39 initial Must, H07 deferred; no implementation evidence. BR-T04/T05 remain retired. The matrix preserves the approved acceptance assertions by reference; detailed design must refine each into deterministic tests, not replace them. No capacity/performance/ROI gate.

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
| BR-H04 / AT-H04 | §3, §7 — fixed historical view under Read |
| BR-H05 / AT-H05 | §3, §5 — accepted transaction metadata and history |
| BR-H06 / AT-H06 | §3–4 — historical and pre-acceptance diff |
| BR-H07 / AT-H07 | Deferred — pagination/continuation; not initial acceptance. Original assertion in V0.7. |
| BR-T01 / AT-T01 | §1, §4–5 — single authority acceptance |
| BR-T02 / AT-T02 | §4–5 — atomic changes, metadata, result and binding |
| BR-T03 / AT-T03 | §3–5 — baseline check |
| BR-T06 / AT-T06 | §5 — Strand-local serialization |
| BR-T07 / AT-T07 | §5–6 — principal-bound full key and canonical input/barrier |
| BR-T08 / AT-T08 | §6, §8 — result/resolve, never-arrived unbound terminal barrier and unknown |
| BR-T09 / AT-T09 | §1, §5, §9 — domain and external effects outside Dot |
| BR-T10 / AT-T10 | §1, §5 — single-Strand only |
| BR-W01 / AT-W01 | §4 — complete Strand workspace and verified scan |
| BR-W02 / AT-W02 | §2–4, §9 — asset-level incremental transfer |
| BR-W03 / AT-W03 | §4–5 — interrupted staging, no partial publication |
| BR-W04 / AT-W04 | §4–6 — durable pending, update, exact accepted baseline and later edits |
| BR-A01 / AT-A01 | §5–7 — trusted SSH identity, inheriting Read/Write/Admin and own/other request scope |
| BR-A02 / AT-A02 | §5–7 — non-disclosing checks |
| BR-A03 / AT-A03 | §5–7 — ordered revoke/accept/resolve and bounded stream |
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

## G-HLD second-round review (historical)

Review input: V0.1 `47b03af36654b2892d394e8fec49c90f02f2f27a`, supplied second-round report and annotation. HD-01–04 review accepted; HD-07 owner confirmed SSH only; HD-05/06/08 revised pending review. R1 durable local pending/terminal reconciliation §6; R2 update and local finalization §4; owner clarification: automatic whole-workspace changes with .dotignore and no user-visible stage/add/rm/selective commit (§4), proposed ignore semantics await review; R3 fresh authorization per bounded output batch §7. See SRS V0.8 and scope-change record. Need targeted independent review and owner approval of scope delta and HLD; consumer backend deferrals explicitly tracked; no whole-architecture re-review, no numeric cost/performance gate. DD and implementation not authorized by this candidate.

## Fourth-round targeted review (current)

Input: HLD V0.2 `e6920d45b8d239d5f35eb8cca8153d9fb4f079bc`. HD-01–07 accepted; HD-08/F3-01 revised. Three-role model replaces independently configurable grants; F3-02 closed by supplied review contingent on role alignment. F3-01: full trusted request key, never-arrived unbound terminal barrier, ACCEPTED input check, NOT_ACCEPTED key/terminal check, UNKNOWN pending. P2 ignore expansion warning added. 64 KiB maximum encoded output batch accepted; no current/history privilege switch. Reference scenarios P01–P10 and F3-01/P2 added. Targeted re-review and explicit owner approval of SRS V0.9 scope delta/HLD V0.3 remain required. No need to revisit HD-01–07. No implementation authorization.

## Evidence

39 initial Must IDs mapped + one deferred H07, two retired IDs unchanged. Design only; no independent re-review or engineering test. G-HLD PASSED by owner on 2026-12-14.

## Final owner decision (2026-12-14)

Owner explicitly approved PR #3 review and merge at `a6f4b1cfbc2eaf5027b8453dea9c485486a21997`. This closes G-HLD, including the recorded scope delta, HD-01–08, F3-01/F3-02, three roles and ignore expansion. Prior pending language is historical. No separate independent review report beyond supplied reviews fabricated; no engineering tests executed. Definition V1.1, SRS V0.9, HLD V0.3 and Roadmap V0.11 frozen. DD may be planned from this baseline; no coding/M0/paid experiment/production or consumer storage DD authorization. Rename in separate PR, not part of the approved technical delta.

Naming note (2026-12-14): the project formerly named Bead is now Dot. Historical gate approvals and their exact reviewed SHAs remain unchanged; nomenclature in this current copy follows the new name. Original review text remains in the pinned historical commits.
