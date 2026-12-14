# Dot · Detailed design

Version: V0.1 — DD started; G-DD OPEN.
Approved baseline: [main 105a62b](https://github.com/yintaitech/dot/commit/105a62bc2e11feb271cf003b96f63a6248c1d80e) (PR #4 rename; PR #3 G-HLD PASSED). [Definition V1.1](../../DEFINITION.md), [SRS V0.9](../requirements/SRS.md), [HLD V0.3](../hld/HLD.md). 39 Must, H07 deferred, T04/T05 retired. No changed normative requirement or new core concept. This is a design phase, not implementation authorization.

## Design sequence

| Volume | Deliverable and review focus | Dependencies | Status |
|---|---|---|---|
| DD-01 | [PostgreSQL storage and authority](DD-01-storage-and-authority.md): physical model, exact history, atomic acceptance, roles, terminal requests, locking | HLD | V0.3 frozen — P1-01/P1-02/P1-03 closed |
| DD-02 | [CLI and SSH wire contract](DD-02-cli-and-ssh.md): command arguments, outputs, status codes, framed content, trusted principal, bound candidate, version negotiation and installation | DD-01 | V0.3 frozen — targeted review passed |
| DD-03 | [Complete workspace and local recovery](DD-03-workspace-and-local-recovery.md): paths and .dotignore, protected metadata, freeze/commit, incremental transfer, crash-safe update, pending and local reconciliation | DD-01/02 | V0.2 conditional alignment — awaits DD-02 V0.4 PR #8 |
| DD-04 | Integrity, backup/reopen and deployment: PostgreSQL configuration, authority fencing, recovery material and operational/security procedure | DD-01/02/03 | Planned |
| DD-05 | Deterministic acceptance and PoC plan: 39 Must oracles, independent expected results, concurrency/fault injection, support bounds, reference scenarios, language/build and implementation slicing | DD-01–04 | Planned |

These are five reviewable design volumes, not five components/services. One executable, PostgreSQL and SSH only. No standalone backend, pagination, partial workspaces, per-asset ACL, remote prepare, new domain objects, object store, HA or DotHub. Concrete language/driver and numeric supported resource limits are not yet selected; DD-05 must record the choices before implementation planning is accepted. Safety and correctness are not deferred.

## Review process

DD-01 V0.3 was approved first because the database authority is the source of all accepted history and terminal results. Close concrete issues before downstream contracts rely on them. Each volume pins the approved predecessors and traces applicable requirement IDs; DD-05 consolidates coverage of all 39 Must and keeps deferred IDs visible. G-DD requires fixed complete DD baseline, resolved blocking issues, independent review and explicit owner approval. No quantitative ROI/performance gate. Design review is not executed acceptance. No formal coding, paid experiment, production or consumer storage integration authorized here. DotHub remains deferred.

## DD-01 review response (2026-12-14)

Review of `cc803d7` identified P1-01 PostgreSQL locking privilege mismatch and P1-02 missing historical transition detection. V0.2 adds a constant repository lock_guard column with narrow UPDATE privilege and immutable revision change_count/change_digest commitments, independent expected-list generation, mandatory pinned-prefix validation, and fail-closed verification/reopen. No new table or public concept. Existing review-positive decisions remain unchanged; both P1 items require targeted review. DD-02 is not started. Engineering acceptance oracles remain unexecuted.

Review of `9898f38`: P1-01 and P1-02 closed by the supplied isolated PostgreSQL test and eight model cases. P1-03 identified a transaction-identity swap not detected by V1. V0.3 extends the existing change_digest to V2 with explicit genesis absence, Transaction ID, trusted request owner and ID, base sequence, accepted input binding and metadata presence/length/digest. Accepted reference/result paths validate the association before disclosure. No new table/column, no reopened HLD. P1-03 remains subject to final targeted review; DD-02 not started. No implementation or new PostgreSQL experiment.

## DD-01 freeze (2026-12-14)

Owner confirmed final review passed and authorized freezing DD-01 V0.3 at `57153cbb1764b31609a9ddece25bbacea62db636`. All three P1 findings are closed at design level; prior pending language is historical. DD-02 is the next design volume. No implementation or engineering acceptance authorized; G-DD remains OPEN.

## DD-02 started (2026-12-14)

DD-01 V0.3 frozen and merged at `d6ab95fe87d5221dae855bb0238ff2d0069fa32c`. DD-02 V0.1 is the next review candidate, with D02-01–07; DD-03 follows after DD-02 review. No changes to the frozen DD-01 technical contract or SRS/HLD; no implementation authorization.

## DD-02 V0.2 commit interface review

One public commit grammar: human-readable -m, optional format-neutral --context, optional --expect exact input digest for review-required callers. Review-bound diff finalizes metadata, freezes complete input internally and returns full original key and validated candidate view. No exposed candidate ID, --freeze or --metadata FILE. DD-01 remains frozen, G-DD OPEN. Downstream DD-03 specifies local protection, publication and pending recovery; DD-05 verifies the contract. No implementation or integration approval.

## DD-02 V0.3 review response

P1 detached recovery requires original authority binding, explicit owner and verified activation succession; DD-04 owns non-restored activation/host key provisioning and continuity proof/fencing. P2 exact Asset Version diff and explicit REQUEST_BINDING_MISMATCH (exit 9, UNKNOWN, no terminal rewrite) added. Commit grammar and DD-01 unchanged. Targeted re-review required; no engineering validation.

## DD-02 freeze (2026-12-14)

Owner confirmed PR #6 review passed and authorized freezing DD-02 V0.3 at `fd32ceae2ce99a8dcfb00a623fae6a2a0e063bfb`. D02-01–07 frozen; all Dot targeted review findings closed at design level. Earlier pending-review notes are historical. DD-03 is next, based on frozen DD-01/02; DD-04 authority continuity proof and DD-05 executed acceptance remain downstream. Consumer review separate, no implementation or production authorization; G-DD OPEN.

## DD-03 started (2026-12-14)

DD-02 V0.3 frozen and merged at `ba1c8033d72632cab5814c4e010103550835d7ca`. DD-03 V0.1 proposes D03-01–07: protected workspace state, canonical paths and ignore rules, exact candidate validation views, durable state/journal, crash-safe materialization and original-key recovery. No new public flags or commands, no local DB; DD-01/02 frozen. DD-04/05 remain downstream; no implementation or engineering acceptance authorized.

## DD-03 V0.2 alignment (2026-12-14)

Independent freeze and final input binding are implemented here only as a conditional design dependency on DD-02 V0.4 PR #8. No new local recovery architecture; no implementation. Re-pin to the approved merged DD-02 baseline before freezing DD-03.

DD-03 V0.2 targeted alignment response 1: independent caller recovery association before final approval, durable approval before commit invocation; approved-before-invocation crash oracle and detached recovery aligned to DD-02 #8 `6231166ab6943d5d58236afc08fcfca69f7da3aa`. Await approved upstream baseline.
