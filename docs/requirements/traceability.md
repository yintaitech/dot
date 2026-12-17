# Dot · Requirements Traceability

> **2026-12-16 · Repo-Local-01 V0.2 (G-RL OPEN).** Map unchanged 39 Must to revised V0.2 T01–24: zero/unique exact directory name, Add terminal, on-demand checkout, single update and root no-target failure, per-Strand head/authority/pending. Previous full collection update is not new acceptance. See [current candidate](../dd/Repo-Local-01.md). Prior contradictory local-layout/CLI text and old performance results are historical. No implementation or scale authorization.

Version: V0.9 — Approved initial CLI scope (unexecuted)

Source: approved Definition V1.1 / SRS V0.9; predecessor merged V0.11 at `4cd9026050721cb822369389ab6ab2e6b9253e39`. V0.7 approved on 2026-12-14 at e9922c0; V0.9 approved by owner on 2026-12-14. All acceptance evidence remains unexecuted. Each row maps one candidate requirement to its Definition source and acceptance assertion in SRS. Scenario references identify the main fixture context, not an assertion of coverage by execution. All rows are unexecuted. The consumer-specific clause-by-clause mappings and decisions remain in respective private consumer records.

| Requirement | Source | Acceptance | Scenario context | Disposition |
|---|---|---|---|---|
| BR-M01 | §4; §5.1 | AT-M01 | S1–S3 | Approved Must / unexecuted |
| BR-M02 | §3; §4 | AT-M02 | S1–S3 | Approved Must / unexecuted |
| BR-M03 | §4; §5.1 | AT-M03 | S1–S3 | Approved Must / unexecuted |
| BR-M04 | §4; §5.1 | AT-M04 | S1–S3 | Approved Must / unexecuted |
| BR-M05 | §3; §5.1 | AT-M05 | S1–S3 | Approved Must / unexecuted |
| BR-M06 | §3; §5.6 | AT-M06 | S1–S3 | Approved Must / unexecuted |
| BR-M07 | §3; §4; §9 | AT-M07 | S1–S3 | Approved Must / unexecuted |
| BR-H01 | §5.1; §5.7 | AT-H01 | S2/S3 | Approved Must / unexecuted |
| BR-H02 | §5.1; §5.6 | AT-H02 | S2/S3 | Approved Must / unexecuted |
| BR-H03 | §4; §5.1 | AT-H03 | S2/S3 | Approved Must / unexecuted |
| BR-H04 | §5.1; §5.5 | AT-H04 | S2/S3 | Approved Must / unexecuted |
| BR-H05 | §5.1 | AT-H05 | S2/S3 | Approved Must / unexecuted |
| BR-H06 | §5.1 | AT-H06 | S2/S3 | Approved Must / unexecuted |
| BR-H07 | §5.5; §5.7 | AT-H07 | Original V0.7 S3 | Deferred — pagination/continuation, not initial acceptance |
| BR-T01 | §3; §5.2; §5.5 | AT-T01 | S1/S2 | Approved Must / unexecuted |
| BR-T02 | §3; §5.2 | AT-T02 | S1/S2 | Approved Must / unexecuted |
| BR-T03 | §3; §5.2; §5.3; Q02 | AT-T03 | S1/S2 | Approved Must / unexecuted; automatic Dot checks only |
| BR-T06 | §5.3 | AT-T06 | S1/S2 | Approved Must / unexecuted |
| BR-T07 | §5.2; §5.4 | AT-T07 | S1/S2 | Approved Must / unexecuted |
| BR-T08 | §5.4; §5.5 | AT-T08 | S1/S2 | Approved Must / unexecuted |
| BR-T09 | §5.2; §7 | AT-T09 | S1/S2 | Approved Must / unexecuted |
| BR-T10 | §4; §5.2; Q01-A | AT-T10 | S1/S2 | Approved Must / unexecuted; initial single-Strand asset write scope confirmed |
| BR-W01 | §3; §5.5 | AT-W01 | S2/S3 | Approved Must / unexecuted |
| BR-W02 | §5.5 | AT-W02 | S2/S3 | Approved Must / unexecuted |
| BR-W03 | §5.5; §5.6 | AT-W03 | S2/S3 | Approved Must / unexecuted |
| BR-W04 | §5.5 | AT-W04 | S2/S3 | Approved Must / unexecuted |
| BR-A01 | §3; §5.7 | AT-A01 | S1/S3 | Approved Must / unexecuted |
| BR-A02 | §5.7; §5.1 | AT-A02 | S1/S3 | Approved Must / unexecuted |
| BR-A03 | §5.2; §5.7 | AT-A03 | S1/S3 | Approved Must / unexecuted |
| BR-A04 | §2; §5.7 | AT-A04 | S1/S3 | Approved Must / unexecuted |
| BR-A05 | §5.7; §6 | AT-A05 | S1/S3 | Approved Must / unexecuted |
| BR-A06 | §5.7; §8 | AT-A06 | S1/S3 | Approved Must / unexecuted |
| BR-I01 | §5.4; §8 | AT-I01 | S1–S3 | Approved Must / unexecuted |
| BR-I02 | §5.4; §8 | AT-I02 | S1–S3 | Approved Must / unexecuted |
| BR-I03 | §5.4; §8 | AT-I03 | S1–S3 | Approved Must / unexecuted |
| BR-I04 | §3; §5.1; §5.4 | AT-I04 | S1–S3 | Approved Must / unexecuted |
| BR-N01 | §5.6; §8 | AT-N01 | S1–S3; W1–W5 | Approved Must / unexecuted |
| BR-N02 | §3; §8 | AT-N02 | S1–S3; W1–W5 | Approved Must / unexecuted |
| BR-N03 | §3; §8 | AT-N03 | S1–S3; W1–W5 | Approved Must / unexecuted |
| BR-N04 | §8; §9 | AT-N04 | S1–S3; W1–W5 | Approved Must / unexecuted |

## Generic consumer capability coverage (historical mappings; H07 deferred)

| Consumer perspective | Candidate requirements |
|---|---|
| Authorized repository/strand discovery and pinned asset catalog | BR-M01, BR-H01, BR-H04, BR-H07, BR-A01, BR-A02 |
| Exact historical content, download and references | BR-M03, BR-M05, BR-M06, BR-H02, BR-H03, BR-A02 |
| Transaction/revision history and supplied metadata | BR-H05, BR-M04, BR-T07, BR-T08 |
| Historical comparison and snapshot | BR-H04, BR-H06, BR-H07 |
| Supported ordinary files, asset-level transfer and bounded reads | BR-M06, BR-W02, BR-W03, BR-H07, BR-N01 |
| Identity, revocation, errors and compatible CLI | BR-A01–A06, BR-I01 |
| Single-Strand atomic acceptance, automatic version checks and independent concurrency | BR-T01–T03, BR-T06–T10, BR-I02, BR-I03 |
| Low integration burden and domain neutrality | BR-M07, BR-N02, BR-N03 |

## Retired identifiers (Q02)

| Historical ID | Historical acceptance | Disposition |
|---|---|---|
| BR-T04 | AT-T04 | Retired: shared business uniqueness/claims are application responsibility |
| BR-T05 | AT-T05 | Retired: independent control state and general related-state atomicity are application responsibility |

These identifiers remain reserved and are excluded from active coverage counts. Application control information represented as an ordinary asset remains subject to standard asset versioning. No consumer's original safety assertion is declared satisfied merely by retiring a Dot requirement.

## Joint-review revision coverage (unexecuted)

| Finding | Existing IDs | Negative oracle |
|---|---|---|
| R1 safe terminal result | BR-T07/T08, BR-I02, BR-W04 | S1 delayed arrival, terminal race, expiry, revoked original submitter and authorized reconciliation, log failure; W4 |
| R2 old backup rollback | BR-I03, BR-A03, BR-T07/T08, BR-I02 | S3.7 revoke/accept/reject after backup, offline restore vs reopening, immutable references; W4 |
| R3 partial workspace deletion | BR-W01/W04, BR-M05 | S1 empty first write; S2 partial scope, unauthorized assets, failed reads, same-path recreate and unsupported rename; W2 |
| R4 fixed view and prior current-only model | BR-H04/H07/A01–A03/A06 | Historical V0.7: permission transition/continuation; current candidate replaces with fixed Read and bounded stream; H07 deferred |
| R5 deferred archive | BR-I04/M05/H02 | S2 logical delete, exact history, unsupported archive |
| R6 architectural value and attribution | BR-N02/N03/N04 | W5 generic reuse, application boundary, no duplicate history authority; quantitative economic comparison deferred by owner direction |

No additional core object or requirement ID; independent review and owner decisions pending.

## Open traceability work

- Pin and review the complete reference application design and extract each normative clause, preserving source-specific responsibilities, safety assertions and deferred requirements in its private mapping.
- Pin the actual reference application baseline and its own backend read requirements; record accepted/revised/deferred/out-of-scope dispositions in its private consumer record. The deferred companion brief is optional, not a gate input. Generic coverage above is provisional.
- Resolve Q01–Q07 and turn each AT assertion into an independent reproducible test with exact workload, expected result, evidence and failure handling before claiming acceptance.
- Confirm no omitted Definition capability, consumer requirement or negative scenario; record independent and owner review conclusions. No gate approval is implied by this matrix.

## Second-round targeted findings

| Finding | Existing requirements | Verification |
|---|---|---|
| F1 frozen candidate diff / acceptance equivalence | BR-H06/W01/W04/T02 | Reference scenarios: second-round F1 oracle |
| F2 read-only result vs active resolution operation | BR-T08/A01/A03 | Reference scenarios: F2 and P02–P05/P08–P10; no separate grant in V0.9 |

R1–R5 design closure and R6 satisfaction under architecture-first scope recorded by supplied round-2 review; F1/F2 revisions accepted by owner on 2026-12-14; no additional independent review claimed. No new active ID, core concept, or quantitative gate.

## Initial CLI scope delta

39 Must candidates + 1 Deferred (H07) + 2 previously Retired (T04/T05). H07 in historical consumer mappings denotes deferred capability, not satisfied. H01/H04/H06/T07/T08/W01/W02/W04/A01–A03 narrowed or clarified; no ID reused. HLD R1/R2: W01/W04/T07/T08/I02, S1/S2 local pending/update/finalization; R3: H04/A01–A03/A06, S3 bounded stream. Full current/old assertion disposition in [scope-change](../hld/scope-change.md); no consumer backend readiness or executed coverage claimed.

Owner clarification: W01/H06/W04 and the whole-workspace ignore oracle cover automatic all-effective-change commit, no stage/add/rm/selective commit, ignore rules and collision-safe update. No new active ID; root rule-file versioning and untracked-only semantics are candidate details.

## Fourth-round traceability

| Finding | Existing requirement | Candidate oracle |
|---|---|---|
| F3-01 never-arrived original key | BR-T07/T08/W04/I02 | F3-01, P03–P05/P08/P09 |
| F3-02 exact accepted historical base | BR-H02/H04/W04/A01 | P01/P05/P06, existing R2 |
| Three-role scope/ownership | BR-A01–A03/T07/T08/H04 | P01–P10; 64 KiB output boundary |
| Ignore-rule expansion warning | BR-W01/H06/W04 | Ignore expansion P2; frozen candidate binding |

39 Must, H07 Deferred, T04/T05 Retired. Historical independent grants/current-only rules are not initial acceptance conditions in V0.9; original approved V0.7 remains traceable. No new requirement ID or test execution.

Owner approval of PR #3 freezes V0.9 scope and mappings, not implementation evidence. Prior V0.7 mappings and deferred consumer obligations remain traceable.

## E6.0 approved acceptance amendment (2026-12-17)

See [E6.0](../engineering/E6.0-closure-scope.md) for the approved AT-W04 / AT-I02 / AT-I03, N01 and G-DOT evidence-boundary delta. All 39 Must mappings retained; the separate ARM 18-row matrix is required for the approved Core + ARM release. Current dispositions remain those in [E5.4](../engineering/E5.4-final-evidence.md); no promotion.
