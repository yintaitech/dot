# Scope change · Initial CLI
Version: V0.1 — Proposed for approval
Previous frozen requirements: Definition V1.0 / SRS V0.7 at `e9922c02058adfc086f304a45b44e24c2a65e9f2`.
Review input: HLD V0.1 `47b03af36654b2892d394e8fec49c90f02f2f27a`, second-round review, HD-07 confirmation and owner clarification on automatic complete-workspace commit. This PR proposes a controlled scope reduction; it does not reopen the whole architecture or silently change the approved baseline.

| Original requirement | Candidate disposition / impact |
|---|---|
| H01 | Complete authorized Strand discovery/catalog via CLI; no backend or asset-level filtering. |
| H04 | Fixed view and exact history kept; single-command stream instead of pagination. |
| H06 | Actual historical and whole frozen candidate diff kept; partial selection deferred. |
| H07 / AT-H07 | Deferred (pagination/continuation); original exact text at V0.7 SHA; no first-release pass credit. |
| W01 | Complete managed workspace; automatic all-effective-change commit, ignore rules; no partial selection, visible staging, add/rm. |
| W02 | Asset-level incremental transfer of complete workspace retained. |
| W04 | Remove partial projection; durable pending and interruption-safe update/finalization; preserve later edits and ignored-file collisions. |
| A01–A03 | Whole-Strand data ACL, separate resolution/disclosure, bounded stream revocation. No per-asset grant. |
| A05 | Existing trusted remote boundary retained; HD-07 confirms SSH. |
| All other Must | Retained unchanged; no new core object or active ID. |

39 Must candidates + 1 Deferred + 2 previously Retired. Old 40 Must and original AT texts remain accessible at frozen SHA; no claim 40/40 initial coverage. Non-goals: application backend browsing, pagination, partial workspace/selection, per-asset ACL, permanent service, HTTP/RPC, HA, distributed storage or proof service. Exact history, atomicity, authorization, safe unknown recovery and preservation of local edits remain.

## Ignore rules

Owner requires .beadignore-style exclusions, automatic additions/modifications/deletions, and all effective changes by default, not Git staging. Proposed design details: optional versioned root .beadignore; rules only omit untracked paths, never hide existing managed assets; tracked descendants of ignored directories still scanned. Rule bytes bound with frozen candidate; ignored untracked files not dirty, update refuses collisions rather than overwriting. Exact pattern grammar in DD. No extra core concept. Protected local immutable candidate is internal recovery/validation state, not a user-visible index. These semantics are candidate decisions subject to targeted review.

## Consumer compatibility boundary

Existing consumers may require backend bounded enumeration, partial projections or more granular permissions; do not interpret CLI streaming as equivalent to H07, nor whole-Strand grants as fulfilling asset-level policies. Keep previous mappings and acceptance obligations, record specific deferrals in private integration review before integration design/approval. No backend adapter required in initial CLI; no application readiness asserted. Consumer-specific details stay in private consumer repository. Consumer storage DD remains deferred.

## Review/approval

HD-07 owner-confirmed. HD-01–04 accepted by supplied review; HD-05/06/08 and R1–R3 addressed in candidate, need targeted review. Definition V1.1 and SRS V0.8 scope change needs explicit owner approval; no retroactive change to G-SRS approval. HLD 64 KiB maximum encoded output batch is a design-author safety proposal, not a performance gate or confirmed owner value. No code/test/deployment authorization.
