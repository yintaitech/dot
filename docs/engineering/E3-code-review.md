# E3 code review handoff

Status: **review candidate, not E3 acceptance or release approval**. Owner requested on 2026-12-15 that implementation and normal regression be completed for a full code review, with the 3,000-revision longitudinal run deferred until the review and its revisions are finished. This handoff does not change DD-05 gates, mark any formal Must as passed, or authorize merge, E4/E5, RDS, consumer integration or production.

## Exact evidence baseline

- PR [#14](https://github.com/yintaitech/dot/pull/14), E2 main base `5b07bec9184adc854020864c67c27c4cabf7de32`.
- Reviewed-for-handoff implementation source `1e303f015199745d2fdb4fffd1d41fc66f6b6917`; normal [CI 49486753337](https://github.com/yintaitech/dot/actions/runs/49486753337), [foundation job 152343248881](https://github.com/yintaitech/dot/actions/runs/49486753337/job/152343248881) SUCCESS, actual checked-out merge `dfc4416b19de98ea02d6f6bcc5c868348f9e2e2d`, tree `09db9049c29078efcaee332b116e33253be14815`.
- Go and Python oracle, actual PostgreSQL 17, Linux/ext4, real SSH/TLS and all normal fixture stages completed. Re-read actual job logs, not only the success badge. Longitudinal job skipped; the log explicitly says `SCENARIO_S4_LONG NOT_RUN reason=regular_regression`. The handoff amendment is documentation only; require a green foundation on the updated review HEAD as well.
- Earlier real longitudinal run at `f7a8184` ([49456728242](https://github.com/yintaitech/dot/actions/runs/49456728242)) completed 3,000 guarded revisions and 16 historical pins in 2,590.243 s. It is evidence for THAT source only; no credit for current review HEAD. Do not dispatch a new long run now.

## Scope and code review guide

Review the complete E3 diff against E2, not only the final test commits. The implementation is one integrated CLI, no separate production service or consumer ontology. The public CLI and trusted host path are integrated; no known failing normal regression at the evidence baseline. Review any design clarifications already in the PR against the owner-approved DD/SRS. No further design change is proposed here.

| Slice | Review focus / implementation entry points | Normal execution evidence |
|---|---|---|
| E3.1 wire | `internal/wire`, `internal/store/*wire.go`, typed scope/terminal/stream verification and bounds | Golden/oracle tests; actual log/snapshot/detail/commit; malformed read and missing-set cases; 10 real accepting-transport interruption cases. |
| E3.2 authority and SSH | `internal/hostconfig`, `internal/sshtransport`, `cmd/dot/serve_linux.go` and succession/protected sender | P01-P10 scoped markers, two snapshot revoke boundaries, 12 actual SSH gated read revoke boundaries and three controls; protected configuration, idle, Agent isolation, catalog, offline verify/succession. |
| E3.3 complete workspace | `internal/workspace` root, registry, scan, immutable generation, checkout/update intent and recovery | Root registration four real process-kill boundaries; Genesis capacity/partial/resume three variants; checkout two and update six action-to-cursor cuts, local record sync/restart and quota negative tests. |
| E3.4 freeze and review | `freeze_*`, `pending_linux.go`, `commit_coordinator_linux.go`, independent Go caller | First/replacement publication 4/4 plus Ignore variants 4/4; independently computed full binding, replacement/Context/asset-only rejection, actual candidate/descriptor/manifest tampering 3/3, durable approval process SIGKILL, read-only diff/status, original candidate and post-freeze edits. |
| E3.5 public CLI and recovery | `cmd/dot`, `internal/workspace/commit_finalization_linux.go`, `internal/store` result/resolve | Six commit publication cuts; ten external SSH fault cases recover exact original keys; detached recovery, result/resolve, rejected candidate retention, live edits and accepted pinned target. |
| E3.6 independent scenarios | `tests/ssh/{scenario_caller.py,permission_caller.py,approvalcaller,checkout_fixture.sh,lost_ack_fixture.sh}`, independent SQL observations | S1/S2/S3 subset complete (S3 200 files); S4 short six windows; shell, Python and nonroot Go callers; real acceptance/negative evidence and exact pin checks. |

## Recent closure batches (all normal CI, longitudinal skipped)

| Source | CI | Verified result |
|---|---|---|
| `e88a8f3` | [49479088089](https://github.com/yintaitech/dot/actions/runs/49479088089) | Four registration and three Genesis resume cases. |
| `0637337` | [49479939259](https://github.com/yintaitech/dot/actions/runs/49479939259) | Four first/replacement Freeze publication crashes, pre/post rename. |
| `b69d5bc` | [49481185647](https://github.com/yintaitech/dot/actions/runs/49481185647) | Five additional real Commit ingress faults, total ten exact key recoveries. |
| `ea735f6` | [49485061579](https://github.com/yintaitech/dot/actions/runs/49485061579) | Replacement/Context/asset-only approval binding and actual three protected artifact corruptions with no authority outcome. |
| `2981517` | [49485984671](https://github.com/yintaitech/dot/actions/runs/49485984671) | Four Ignore carry crash variants, re-ignore/re-expose, exact bytes. |
| `1e303f0` | [49486753337](https://github.com/yintaitech/dot/actions/runs/49486753337) | Durable approval subprocess crash, direct Ignore warning bound to accepted input; previous batches rerun successfully. |

## Evidence and remaining gates

The following separates executed scoped evidence from unproved claims. Code review should challenge the implementation and trace completeness; a test marker is not permission to claim the entire DD-05 campaign passed.

- P01–P10: all named fixture cases present and executed; P07 snapshot uses ordinary actual SSH and two gate cases; show/log/diff use a test-only writer gate driving production admission code on SSH/TLS/PG. It does not prove arbitrary in-flight TCP buffering behavior. Production protected sender and read components require separate review for all possible conditions.
- F-WIRE: actual accepting request prefix, selected truncated input streams, lost/truncated terminal, finalization read failure and killed client (10 cases), snapshot malformed needed sets, log/show/diff malformed requests with 24 negative markers and three positive controls; codec/control/digest/EOF unit tests. Not every byte offset, stream size or network failure combination has a standalone actual SSH fixture.
- F-LOCAL: actual process kills and syscall error injection at selected state, registration, Freeze, commit, checkout/update action and restart barriers, logical 2 GiB quota and retained artifact evidence. Not physical power-loss proof or exhaustive all artifact/path/cleanup permutations. Inspect durable selected-state/dir fsync and failed cleanup sequencing during review; no speculative pass for missing evidence.
- F-REVIEW/F-IGNORE: actual superseded approval, changed Message/Context and asset-only expectation, independent persisted approval crash, actual tamper denial, frozen vs live bytes, direct/guarded warning, historical rule reversal/update, carry crash/re-ignore and rejected candidate preservation across separate cases. Formal consumer `J-FREEZE-IGNORE-01` remains separately owned; combinations not independently executed (e.g. all carry/rejection/replace permutations) stay unclaimed and reviewer may request targeted regression.
- S1–S4: real independently checked scoped scenarios and earlier long run; do not elevate S1–S3 subsets to full consumer or formal negative-condition acceptance. Map component E1/E2 corruption, concurrency, SQL atomicity evidence only within its actual scope; review the mixed end-to-end coverage and any missing assertions. S3.7 stale backup/controlled loss actual restore, F-LOSS/RDS remain E5. Full max-metadata 100,000 history discovery, controlled 100/1,000/10,000 benchmark and resource campaigns remain E4; lower-scale evidence is no substitute.
- Formal product Must: **0/39**, unchanged. No completed E3 gate, production or consumer release; no cost-bearing tests.

## Review and final validation sequence

1. Review exact updated PR HEAD, including the complete E2→E3 diff, previous review decisions, authorization/no-disclosure, full input binding, original-key uncertainty, durable workspace transitions, complete history and minimal trusted surface. Report actual blocking issues and coverage gaps; do not auto-approve or merge.
2. Resolve review findings with minimum changes and ordinary foundation CI. Require final candidate/base/merge tree provenance and trace all material remaining E3 evidence; if the reviewer identifies missing E3 short tests, execute them before final gate. Do not hide blockers or reduce acceptance scope.
3. Only after review and revisions complete, explicitly dispatch the 3,000/16-pin longitudinal test once on the exact final reviewed candidate. Verify foundation and longitudinal, receipts, histories, and checked-out tree; if code or base changes after test, reconcile and rerun the necessary evidence. E3 closure still requires independent approval and owner decision. Keep E3 OPEN until that gate.
