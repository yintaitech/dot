# Dot · Detailed design

Version: V1.0 — Detailed design Frozen; G-DD PASSED (2026-12-14).
Approved baseline: [main 105a62b](https://github.com/yintaitech/dot/commit/105a62bc2e11feb271cf003b96f63a6248c1d80e) (PR #4 rename; PR #3 G-HLD PASSED). [Definition V1.1](../../DEFINITION.md), [SRS V0.9](../requirements/SRS.md), [HLD V0.3](../hld/HLD.md). 39 Must, H07 deferred, T04/T05 retired. No changed normative requirement or new core concept. This is a design phase, not implementation authorization.
Approved current baseline: PR #9 frozen main `c00d37d459d5f2ee031671411427b1f8c75c2a70` plus PR #10 reviewed technical head `519cfa91fc464c1fbba514f6c1b617f3ac0858dd` and approved nonblocking P3-01 clarification. Definition V1.2, SRS V0.10, HLD V0.4, DD-01 V0.4, DD-02 V0.6, DD-03 V0.4, DD-04 V0.2, DD-05 V0.3. Prior approved baselines retained in Git history. 39 Must, H07 deferred, T04/T05 retired; six core concepts unchanged. G-DD PASSED; design only.
## Design sequence

| Volume | Deliverable and review focus | Dependencies | Status |
|---|---|---|---|
| DD-01 | [PostgreSQL storage and authority](DD-01-storage-and-authority.md): physical model, exact history, atomic acceptance, roles, terminal requests, locking | HLD | V0.4 frozen — limited recovery amendment |
| DD-02 | [CLI and SSH wire contract](DD-02-cli-and-ssh.md): command arguments, outputs, status codes, framed content, trusted principal, bound candidate, version negotiation and installation | DD-01 | V0.6 frozen — limited log amendment approved |
| DD-03 | [Complete workspace](DD-03-workspace-and-local-recovery.md): paths and .dotignore, protected metadata, freeze/commit, incremental transfer, crash-safe update, pending and local reconciliation | DD-01/02 | V0.4 frozen — limited recovery amendment |
| DD-04 | [Integrity, backup/reopen and PostgreSQL deployment](DD-04-integrity-recovery-and-deployment.md): database logical recovery, planned continuity and controlled-loss new lineage | DD-01/02/03 | V0.2 frozen — joint review passed |
| DD-05 | [Deterministic acceptance and PoC plan](DD-05-acceptance-and-poc.md): 39 Must oracles, golden vectors, S1–S4, concurrency/fault injection, support envelope, build and core-first implementation; 100/1,000/10,000 Revision measurements | DD-01–04 | V0.3 frozen — second-round review approved |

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

## DD-02 V0.4 limited revision

Independent `dot freeze` replaces metadata-bearing diff; plain diff remains read-only. Freeze returns original authority/key and asset_digest; caller finalizes metadata, computes full input_digest, durably persists original authority_binding/full request key/base Revision ID and sequence/full input_digest before final approval, then durably records that approval before commit. Commit grammar unchanged; DD-01 storage/terminal contracts unchanged. DD-03 and consumer align in review; V0.3 remains normative until V0.4 is approved. No implementation authorization.

V0.4 targeted review response 1: mandatory recovery association independent of workspace; metadata and asset_digest are optional supporting data, not substitutes for final input_digest. Approval after durable association, approval durable before invocation. Crash after approval before invocation: resume same input only with trusted no-send proof, intact bytes and current authorization, else original-key recovery. DD-01 unchanged; pending review, no executed tests.

## DD-02 V0.4 freeze (2026-12-14)

Owner confirmed PR #8 re-review passed and authorized freezing DD-02 V0.4 at `6231166ab6943d5d58236afc08fcfca69f7da3aa`. Both V0.4 P1/P2 closed at design level. V0.4 supersedes V0.3, with no further change to reviewed technical sections. Earlier pending notes historical. DD-03 and consumer design require re-pinning and separate review. DD-01 unchanged; G-DD OPEN. No implementation or executed acceptance.

## DD-03 V0.2 re-pinning (2026-12-14)

DD-03 PR #7 V0.2 preserves the existing local workspace design and aligns with the approved DD-02 V0.4 merged at `eadcd7c5ae99c2fa0d4570ac28dfc7e1d462b3e7`. Upstream dependency satisfied; DD-03 independent review remains open. No implementation or executed acceptance.

## DD-03 V0.3 targeted joint review response (2026-12-14)

P1-01 durable ignore-expansion carryover across base publication; P2-01 exclusive-lock restart durability barrier before dependent mutation/send/cleanup; P2-02 root .dotignore absent or legal regular file only, prohibited descendant paths also rejected in history validation. DD-01/02 unchanged. Consumer joint acceptance condition retained. Pending targeted joint re-review; no executed engineering tests.

## DD-03 V0.3 freeze (2026-12-14)

Owner confirmed joint targeted re-review passed, authorized freeze at `0ae56ca5bb33c34e06be53dcdf03bb4f4510f779` and Business #23. All three DD-03 review findings closed at design level. DD-04 is next, based on frozen DD-01/02/03. Joint acceptance J-FREEZE-IGNORE-01 and fault-injection oracles remain unexecuted engineering requirements. No technical change to reviewed DD-03; DD-01/02 unchanged; G-DD OPEN. No implementation authorization.

## DD-04 started (2026-12-14)

Historical DD-04 V0.1 proposed a managed PostgreSQL availability profile, strict durability and verified primary incarnation, restricted SSH, explicit activation/fencing, isolated database backup/restore and independent full required recovery boundary. Provider-managed node switching does not imply Dot automatic failover; fail closed if actual RDS profile/continuity proof is unavailable. DD-01/02/03 frozen; DD-05 downstream. No cloud provisioning, costs, implementation or executed acceptance authorized.

## DD-04 V0.2 limited review response

R01–R07 remove physical-node identity/admission protocol, mandatory standby sync, custom binary recovery export and extra locks; distinguish ordinary logical-endpoint reconnect, full continuous successor and explicitly approved controlled-loss restart in new lineage. Limited upstream candidates Definition V1.2, SRS V0.10, HLD V0.4, DD-01 V0.4, DD-02 V0.5, DD-03 V0.4; prior frozen versions remain normative until joint approval. Normal transaction schema, CLI, descriptor, workspace recovery and 39 Must unchanged except explicit disaster policy. Business companion revision handles retired-baseline gate without fabricating old terminal. G-DD OPEN, no implementation or tests.

## DD-04 V0.2 joint targeted re-review response 1

P1-01: partial-scope restore must account for Repository Admin inheritance, withhold covering membership until all covered authority is verified/no isolation conflict; verified direct Strand grants can recover first. P2-01: generic consumer responsibility and batch approvals, Business owns detailed recovery. P2-02: DD-05 must measure commit/checkout/single-asset history, prefix verification share of lock hold, DB/SSH incremental read volume, storage amplification at 100/1,000/10,000 Revisions per Strand using reproducible controlled workload; no pre-design optimization or numeric performance gate. Prior frozen baselines unchanged until joint approval. No tests executed.


## Joint limited recovery-policy approval (2026-12-14)

Owner confirmed joint re-review passed and authorized freezing Dot PR #9 reviewed technical head `c4f7efa778115d3432c6e5e8a05cbf15bd324f3c` together with the separately recorded consumer-side review. Definition V1.2, SRS V0.10, HLD V0.4 and DD-01 V0.4 / DD-02 V0.5 / DD-03 V0.4 / DD-04 V0.2 approved as a single limited recovery-policy baseline. R01–R07 and P1-01/P2-01 closed at design level. P2-02 long-history measurements carried to DD-05, not executed. Earlier candidate/pending and previous-version status notes are historical; this decision controls current status. Normal acceptance, roles, exact input binding and history commitments unchanged except reviewed limited recovery policy. DD-05 next; G-DD OPEN. No implementation, paid testing, cloud provisioning, production or consumer DD authorization.

## DD-05 V0.1 review candidate (2026-12-14)

Based on frozen Dot main `c00d37d459d5f2ee031671411427b1f8c75c2a70` and the independently recorded consumer-side contract. D05-01–07 propose Go/PG17/Linux, explicit L1 limits, independent golden fixture constants and 39 Must coverage, S1–S3 plus synthetic longitudinal customer S4, fault/security campaign, separate actual RDS and joint consumer evidence, long-history measurement, core-first delivery gates. No tests or implementation executed. G-DD OPEN pending review/approval; coding and paid resource authorization separate.

## DD-05 V0.2 targeted review response (2026-12-14)

Review baseline `a173cff6f688692af13b5debf69d936d9c0be555`. P1-01: final manifest files + distinct non-root implied ancestor directories ≤100,000, cumulative authority and local checks plus separate physical scan bound. P2-01: complete compact JSONL log discovery for all 100,000 accepted transactions; exact metadata via existing show, human log Message retained. P2-02: split structural prefix, actually returned/reused bytes and unused historical bytes/full verify oracles; frozen DD-01 verification cost unchanged. 39 Must and encoding fixtures unchanged; H07 deferred, T04/T05 retired. Prior Go/PG17/Linux and core-first plan retained. G-DD OPEN; no engineering tests, cloud use or implementation authorized.

## Limited log selector alignment (2026-12-14)

Owner requested simple fixed historical start for log. PR #10 additionally proposes DD-02 V0.6 / DD-05 V0.3: reuse --revision REVISION_ID, inclusive descending and existing --limit; compact machine log, exact detail via show. Prior DD-02 V0.5 remains normative until approved. No SRS/HLD changes, H07 still deferred, no cursor/session or new public command. 39 Must retained. No implementation or executed tests, G-DD OPEN.


## G-DD approval and freeze (2026-12-14)

Owner supplied the second-round Approve review and authorized the design freeze of PR #10 at reviewed technical head `519cfa91fc464c1fbba514f6c1b617f3ac0858dd`, with P3-01 expressly permitted as a nonblocking freeze clarification. DD-02 V0.6 and DD-05 V0.3 frozen; P1-01/P2-01/P2-02 closed, D05-01–07 approved, P3-01 clarified: log --limit 1–100000, invalid values exit 2, positive values above supported range exit 8, no silent clamp. All five detailed design volumes complete. G-DD PASSED; earlier candidate/pending/open notes are historical. No other technical change to reviewed design. 39 Must mapped, original golden fixture section unchanged (independent review reported 23/23); no engineering test executed, RDS and consumer verification pending. E0/M0 is the next engineering stage, subject to separate explicit owner implementation authorization. No coding, cloud provisioning, paid experiments, production, or formal consumer implementation authorized by G-DD. G-DOT and G-INTEGRATION remain future gates.

2026-12-15 owner-approved limited CLI amendment: DD-02 V0.7 / DD-03 V0.5 (friendly checkout/init, exact authorized label resolution, explicit Genesis-only local init and renamed operator bootstrap). DD-01/04/05 companion amendment sections apply only to this limited change. Prior frozen decisions outside this scope remain binding; implementation/independent review open.

## Repository scale follow-up

[Registry Scale-01](Registry-Scale-01.md) code reviewed and merged, coordinated capacity acceptance still OPEN. [Repo Scale-02](Repo-Scale-02.md) is a separate design candidate for complete remote catalogues and bounded synchronization; no frozen DD baseline or historic acceptance is silently changed.

## Initial clone performance follow-up

[Repo-Fast-Init-01](Repo-Fast-Init-01.md) is a detailed design review candidate responding to the actual 1k/10k calibration and the owner speed-first fresh clone preference. Formal large scale remains paused.

## Repository self-contained architecture (2026-12-16)

[Repo-Local-01 V0.3](Repo-Local-01.md) + [impact and retirement map](Repo-Local-01-impact.md) are the current **G-RL re-review candidates**. Cancels whole-Repo Update, persistent catalog/observation, complex name mapping. Unique legal Strand name=directory; Add terminal safe release, thin clone final authorization. V0.2 scope retained; V0.3 final targeted review (exact known-head continuity, last auth after private fsync, concurrent READY confirmation). Earlier V0.1 superseded; old global registry source remains until separately authorized replacement. PR21 Draft, no coding/scale/E5. Remote Catalog/batch snapshot and prior performance evidence retained.

## Independent Authority Remote Management (2026-12-16)

[ARM-01 V0.2](ARM-01-authority-remote-management.md) is a design-only re-review candidate responding to the joint Dot/DotWorks review at `0c7d187`. It proposes standalone management clients through restricted SSH, local Authority Admin enrolment, dedicated management credentials/privilege boundary, remote namespace/repository/principal/key operations, public ordinary authorized catalog, authenticated capability probe, dual-lane DB binding and explicitly disabled management restoration. Existing Repo roles, history and E5 scope unchanged pending explicit approval. No implementation, migration, deployment or new acceptance result.
