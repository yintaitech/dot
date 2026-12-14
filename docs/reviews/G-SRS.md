# G-SRS · Requirements Gate Status

Version: V1.0 — Approved
Decision: PASSED by owner on 2026-12-14. HLD design authorized; no implementation authorization.

## Inputs and current state

| Input | Status |
|---|---|
| Definition | V1.0 review candidate in this PR, revised from merged V0.11 at `4cd9026050721cb822369389ab6ab2e6b9253e39`; candidate approval/freeze pending |
| Roadmap | V0.10 review candidate in this PR; previous V0.7 at merged commit |
| SRS, scenarios, traceability | V0.7 candidates in this PR; 40 active requirements, 2 retired IDs; no tests executed |
| Primary consumer backend reads | Required generic authorized listing/history/diff/exact content; merged reference baseline available; joint review started |
| Independent companion product | Deferred by owner; existing brief optional; no G-SRS, release or integration dependency |
| Long-lived reference application | Owner approved and merged the simplified architecture baseline; exact reference and candidate SHAs, consumer mapping and 40-requirement necessity review are recorded in the private application coordination record. Prior detailed designs are reference inputs, not mandatory implementation contracts. The initial review is a design-author proposal, not independent approval. |
| Independent review and project-owner decision | Pending |

## Recorded scope decision

Q01-A (2026-12-14): the project owner confirmed that initial cross-Strand atomic asset writes are unsupported. BR-T10 now requires explicit rejection without partial effects. Q02 (2026-12-14): the owner assigned external state, cross-Strand business dependencies and shared constraints to applications and approved simplifying Definition and SRS accordingly. General condition transactions and separate control-state management are out of scope; BR-T04/T05 retired. Dot access authorization, atomic version acceptance, durable results and integrity remain required. Q01-B/C/D and Q03–Q07 remain open; candidate baseline and consumer compatibility must still be reviewed. Consumer-specific trust assertions remain the application's responsibility and must be independently revalidated. No G-SRS approval is implied.

Q03 scope clarification: versioned assets only, small and ordinary files, asset-level increment; no dedicated non-versioned storage or huge-file optimization in initial scope. Numeric limits and workload thresholds are deferred from G-SRS. Consumer execution may use a fixed workspace and at most one accepted commit, with separate append-only evidence. Consumer-specific mapping is available; author necessity review started, formal semantic decisions and independent review remain pending; no gate approval.

## Joint-review revision (2026-12-14)

Owner confirmed product positioning: applications manage assets with complete accepted history like ordinary files without building versioning, atomic commit and history recovery themselves. Definition V1.0 remains a review candidate. R1–R3 addressed in revised requirements and negative scenarios, not independently closed. At V0.4 W5 proposed A/B/C; superseded by architecture-first owner direction below. Q01-B/C/D and Q03–Q07 remain open. Other review findings require reconciliation; no engineering validation or approval claimed.

## Full joint-review response (2026-12-14)

R1–R6 now have candidate contract/negative-oracle revisions, including original-input association and revoked-submitter recovery, offline restore vs service opening, partial projection deletion, current-only read transitions, deferred storage archive and W5 maintenance/full first-consumer cost. V0.5 proposed numerical targets; these are superseded by V0.6, not awaiting approval. No additional core object or active requirement. Independent re-review and explicit consumer/owner conclusions pending; no claim that findings are independently closed. Private source review and application-specific traceability remain in consumer repository.

## Owner direction: architecture-first gate (2026-12-14)

G-SRS judges independent architecture, reuse across application/Agent refactors, responsibility boundaries and correctness/safety contracts. Capacity, performance, resource, RPO/RTO timing, A/B/C cost comparison, percentage reductions and cost horizon are not gate prerequisites. SRS V0.6 supersedes prior quantitative proposals. Later design/implementation can define practical limits and validate real workloads; no measured economic claim is implied. R1–R5 safety semantics remain; R6 is treated as architectural value and honest attribution, with quantitative comparison deferred. Independent re-review and owner approval still required.

## Second-round review and targeted response (2026-12-14)

The supplied independent round-2 review of Dot `71c9a6c` recognizes independent architecture, six concepts and single-Strand scope; R1–R5 closed at design level, R6 satisfied under architecture-first scope. F1 (candidate diff before acceptance with exact frozen-input binding) and F2 (separate result disclosure and active resolution authorization) are the only new findings. V0.7 revises existing requirement IDs and negative oracles; targeted independent re-review remains required. No need to reopen overall architecture or quantitative criteria. Owner semantic decisions and G-SRS approval remain pending; no HLD or implementation authorization.

## Exit conditions

1. Pin all actual source and candidate revisions in appropriate review records.
2. Complete consumer-specific traceability and document generic coverage, retained application responsibility, any deferral and impact.
3. Confirm recorded Q01-A/Q02 scope and resolve remaining SRS decisions, including semantic scope, authorization, recovery and reuse boundaries; close blockers. Numeric performance/cost thresholds are excluded.
4. Obtain recorded consumer and independent reviewer conclusions, then explicit owner approval of the fixed SRS baseline.
5. Only then permit HLD planning under the applicable authorization. No consumer implementation is required to pass G-SRS.

No actual implementation, paid test, production access, technology freeze or gate approval is authorized by this record.

## Final owner decision (2026-12-14) — authoritative current status

Owner approved the selected final decision, including the reviewed Definition V1.0, SRS V0.7, remaining semantic Q recommendations, both PR merges and Dot HLD entry. Reviewed Dot SHA: `edc1f87e217601b49d3f3f3efe6e0fad76fb4937`. The earlier pending statements above are historical. Owner accepts the F1/F2 targeted revisions; design-author static recheck is not a separate independent review, and this record does not fabricate one. All 40 Must/AT remain unchanged; test scenarios remain unexecuted. Architecture-first scope, six core concepts, two retired IDs and one authoritative single-Strand commit unchanged. No quantitative gate, formal code, M0, paid experiment, deployment or production authorization. Companion product deferred. HLD must be separately reviewed before implementation.

## Subsequent HLD scope-change candidate (not a new approval)

The G-SRS V0.7 approval at e9922c0 remains valid and unchanged. PR #3 proposes SRS V0.9 and Definition V1.1 to defer H07 pagination/continuation and limit initial data authorization/workspaces to whole Strand. Owner clarification: automatic effective change detection, all effective changes by default, ignore rules, no user-visible staging/add/rm/selective commit. This is a controlled requirements delta, not a retroactive rewrite of G-SRS or a claim of full consumer coverage. Explicit owner scope approval and targeted G-HLD review required before the new scope becomes authoritative; private consumer impact must remain tracked. HD-07 SSH decision confirmed. Fourth-round HLD review adopts inheriting Read/Write/Admin, replacing independent grants in the proposed scope; result/resolve remain distinct operations, full trusted principal-bound key and never-arrived terminal barrier are required. HLD V0.3 responds to F3-01 and ignore-rule expansion warning; original V0.7 approval remains historical authority pending scope approval. No implementation authorization.

## Subsequent G-HLD approval (2026-12-14)

Owner approved PR #3 at reviewed SHA `a6f4b1cfbc2eaf5027b8453dea9c485486a21997` and its merge. Definition V1.1 / SRS V0.9 now supersede the approved V1.0 / V0.7 initial scope; prior approval remains historical. G-HLD PASSED. No new engineering evidence or implementation authorization; consumer deferrals remain tracked.

Naming note (2026-12-14): the project formerly named Bead is now Dot. Historical gate approvals and their exact reviewed SHAs remain unchanged; nomenclature in this current copy follows the new name. Original review text remains in the pinned historical commits.
