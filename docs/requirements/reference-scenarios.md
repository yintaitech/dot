# Dot · Reference Scenarios

> **2026-12-16 · Repo-Local-01 candidate amendment (G-RL OPEN).** New synthetic lifecycle and failure scenarios replace the old creation/location commands with Repo clone/init and explicit single directory add; accepted-history S1–S4 oracle unchanged. See T01–24 and RLA-25..35; all pending. See [Repo-Local-01](../dd/Repo-Local-01.md). Earlier conflicting local-layout/CLI text is pre-G-RL history, not an additional proposed runtime path. No code/scale execution authorized.

Version: V0.9 — Approved initial CLI scope (unexecuted)
All fixtures are synthetic, deterministic and domain-neutral at the infrastructure layer. The notation below is logical, not CLI syntax or a persistence schema. Rn and Vn are illustrative labels, not mandated ID formats. Compare against an independent expected-state oracle, not a second Dot query alone. Each case uses the same six core concepts.

## S1 · Long-lived application state

Initial: repository P, strands S-A and S-B, each with state.json and notes.md. A trusted application decides domain legitimacy, manages external state and any shared business constraints, and submits candidates. Dot only checks its own access permission, baseline revision and storage integrity. A Repository Operator has access to both S-A/S-B; a principal in another Repo has no access to either.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S1.1 | Initialize both strands | independent R1 states; stable identities |
| S1.2 | edit S-A state.json and add attachment.bin in one commit | S-A R2 only; exact asset bytes and metadata; S-B unchanged |
| S1.3 | S-B commits an asset containing the same application identifier as an S-A asset | S-B advances independently if Dot checks pass; Dot does not enforce domain uniqueness; application is responsible for that rule |
| S1.4 | two valid independent edits in different Strands | both accepted; no global version conflict |
| S1.5 | revoke Dot write permission before acceptance; separately test revocation after acceptance | acceptance follows reviewed Dot authorization ordering; no unauthorized acceptance; no retroactive rewriting |
| S1.6 | lost response after acceptance and repeat original identity | original result recovered; no new revision or duplicate transaction |
| S1.7 | unauthorized list/read/reference/result lookup | no protected bytes, metadata or existence disclosed |

R1 negative oracle: delay an original request before arrival, query absent identity (not terminal), race safe resolution against arrival, release delayed copy after terminal non-acceptance, restart and repeat. Only original acceptance or irreversible non-acceptance is safe; unresolved scope remains isolated. Verify authorized and unauthorized result access; after accepted K advances to another Revision, drop original response and fail app-log append, recover original Transaction, Revision, baseline and input association via scoped Admin explicitly targeting the original principal after that subject loses Write access. Test input/metadata/evidence/scope mismatch and retention boundary. Query alone is read-only. Empty-Strand concurrent first write has one winner; valid no-op and metadata-only requests have terminal non-acceptance and no new history; stale no-op fails checks.

Negative variations: stale revision; mismatched request identity/input; asset integrity failure; remote disconnect; unauthorized cross-scope lookup. Q01-A: initial cross-Strand asset writes are unsupported. Test a single request modifying two Strands in the same Repository and across Repositories; reject both without any partial asset, revision or accepted-result effects. A single-Strand multi-asset transaction remains supported. Q02: external state coordination, cross-Strand dependency checks and shared business constraints belong to the application. Verify ordinary assets containing application control information are treated as ordinary content, not as conditions. Never substitute sequential commits for atomicity.

## S2 · Evolving agent memory

Initial: repository M, strands memory and research; memory contains facts.md V1 and open-items.json V1; research has sources.json. The app decides what is fact and what responsibility remains open. Stable historical references are generic, not a domain inference feature.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S2.1 | checkout memory R1; offline edit facts and leave open-items unchanged | no accepted history during editing |
| S2.2 | trusted commit with provenance referring to prior version | R2; facts V2, open-items V1; supplied provenance linked to correct transaction |
| S2.3 | correct facts using an exact old reference; preserve open-items | R3; facts V3; previous versions reproducible; independent research unchanged |
| S2.4 | concurrent stale update based on R1 | conflict; never overwrite R3 silently; local candidate retained |
| S2.5 | logical deletion of facts; read previous snapshot with authorization | current view excludes active facts; R1–R3 retain exact historical bytes |
| S2.6 | independent evaluator reads history and metadata | reproducible state; absence of reasons remains absent; no inference by Dot |

Negative variations: invalid historical reference, denied historical read, candidate refresh overwrite, corrupted content, unsupported storage archive/physical purge, logical deletion and exact historical read. R3 (earlier requirement review): incomplete checkout or failed scan cannot infer deletion; only complete Strand workspaces supported, partial projection/selection explicitly rejected. Delete then recreate same path with new identity; unsupported rename explicitly rejected, ordinary path changes not inferred as rename. W5 reviews whether applications can reuse the same history infrastructure across refactors without bespoke version mechanisms.

## S3 · Knowledge collections and authorized CLI history

Initial: repository K, strands manuals and datasets; 200 text/structured/binary fixtures (seed fixed), two subjects with different read scopes. Include an ordinary binary fixture from W2; no GB-scale mandate.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S3.1 | create text, structured content and binary file in same transaction | exact versions accepted atomically |
| S3.2 | stream a fixed R1 via CLI; concurrent commit creates R2 | with continuing Repository Operator/Admin, complete fixed R1 without duplicate or missing entries despite R2; actual grant revocation terminates, no switch or false complete |
| S3.3 | download old binary, compare R1/R2 | exact bytes; truthful added/modified/deleted diff; unsupported content-level diff identified |
| S3.4 | update one asset, incremental get/commit | unchanged content not unnecessarily retransmitted; full logical state matches oracle |
| S3.5 | revoke access during checkout/show/log/diff stream; attempt cross-Strand reference | revalidate at start and each bounded batch against fresh authority; stop new unauthorized batch admission, record already delivered/in-flight bytes, no false complete |
| S3.6 | interrupt ordinary-file upload, corrupt or remove historical fixture in test copy | no partial accepted revision; corruption detected; no substitution of current content |
| S3.7 | backup, then revoke access, accept X and establish terminal non-acceptance for Y; restore old point | R2: no revoked access reactivated, no X/Y replay, no missing history presented as continuous; resume only after trustworthy reconciliation of current permissions, terminal results and history; otherwise isolate affected scope and report gap/unknown. Test offline restore separately from reopening; historical reference returns original bytes or explicit unavailable, never new bytes. |

Negative variations: stale cache, unknown outcome, unauthorized digest, unavailable content, unsupported preview, malformed request and unsupported version. Consumer rendering is outside Dot; generic retrieval must provide machine-readable distinctions without leaks.

## Cross-cutting test protocol

Use fixed seed and independent fixture manifest of identities, byte digests, version relationships, expected permissions and accepted transactions. Exercise failure before/during/after acceptance, lost response, concurrent stale state, invalid input, permission change, storage corruption, restart and backup. Record exact build, environment, workload and observed authority outcome. For security failures test both existing and nonexistent unauthorized resources; avoid exposing the oracle data to the unauthorized caller. Performance and cost measurement are optional later work; G-SRS reviews the contracts, not benchmark numbers. These scenarios are design artifacts, not test results.

## W5 · Reusable infrastructure

Review all three scenarios using the same core contract. The application can change domain structures, asset kinds or optional provenance without redesigning the history/acceptance mechanism. No bespoke application history table, second acceptance authority, full manifest or per-asset remote CLI loop on the ordinary path. Later implementation validates the contract through the scenarios and their fault cases; A/B/C comparative implementation, maintenance cost and numeric targets are optional future studies, not a G-SRS prerequisite.

## Second-round targeted negative oracles

- F1 (H06/W01/W04/T02): from fixed R1 with A/B/D, edit A, delete B, add C, preserve D; freeze and inspect actual whole-workspace diff including baseline, complete manifest, old identity/version and exact candidate bytes or binding. Preview creates no accepted history. The accepted change set must exactly match the reviewed frozen input. Test candidate content, path, metadata/evidence changed after review; old binding rejects changed input, fresh review can submit. Test stale baseline and revoked authorization, incomplete checkout, cross-Strand access and failed scan: no unreviewed acceptance or disclosure, no inferred deletion without a trusted complete workspace. New asset has no accepted version before commit. No remote prepare transaction needed.
- F2 (T08/A01/A03): delayed K owned by A; Ungranted principals and unrelated Operator B cannot query or resolve A's key, denied attempts have no effect; A's Operator result is read-only. A or scoped Admin can resolve in a race with K, with either original acceptance or irreversible non-acceptance; accepted result cannot be undone. Downgrade before effective resolution, wrong scope and spoofed principal have no terminal effect. Query remains read-only even for Admin.

These are unexecuted contract oracles for targeted re-review, not engineering results.

## HLD V0.2 targeted oracles (candidate)

- R1: persist K and immutable candidate before any send; kill CLI before send, during send, after remote acceptance and before local finalize; restart detects pending. Read/status/history permitted, update/new commit blocked for this workspace only. Missing result remains unknown; current owner Operator or Repository Admin may resolve to a terminal barrier for a never-arrived key, without candidate input binding. Local recovery clears pending only after durable reconciliation of the verified full key and terminal result; ACCEPTED additionally requires exact input association. Independent workspaces can submit; stale baseline still conflicts. Denied resolution/result, identity mismatch or unknown cannot clear pending. Preserve candidate on non-acceptance.
- R2: dirty update refuses; clean update pins target and transfers changed/missing bytes; inject interruption at staging/publication/metadata boundaries, recover verified old or new complete state or block with explicit recovery required. Accepted K produces R2; live files edited after freeze and another writer advances R3; local finalize sets exact R2 manifest without overwriting later edits, even when response/local publication fails. No duplicate acceptance, no auto merge/stash. Incomplete checkout or ambiguous scan cannot infer deletion.
- R3: for checkout/show/log/diff, revoke Read between batches; concurrent advance of head does not affect pinned R1; no new batch authorized after effective revoke, already admitted/in-flight bytes recorded. No complete success marker on interrupted/denied stream; checkout does not publish partial workspace. Continuing Read (including inherited Read) allows fixed R1 to finish. Verify 64 KiB maximum encoded payload batch and no preauthorized unbounded queue; no pagination/cursor requirement.

H07/AT-H07 deferred in V0.9 candidate; original fixtures retained at approved V0.7 SHA. These are design oracles, not test results.

## Whole-workspace ignore oracle (candidate)

W01/H06/W04: start complete base with tracked A, B and .dotignore (or add the optional rule file); modify A, delete B, create C and ignored temporary T. Diff/commit includes every effective change (A/B/C and any changed rule file) without add/rm or selection, omits T. A tracked file matched by a new rule remains tracked; a tracked descendant under ignored directory is still scanned. Invalid rule or tracked scan failure rejects, no false deletion. Only ignored untracked files do not dirty workspace; update must refuse rather than overwrite an ignored local file colliding with a target asset. Freeze rule bytes and candidate; post-freeze effective edits remain local and cannot enter accepted input through old binding. Test initial empty workspace and missing/incomplete manifest separately. Proposed rule-file versioning/untracked-only semantics await review.

## Fourth-round targeted oracles (HLD V0.3)

All cases use two users A/B with distinct server-bound Principal IDs, two Strands and a separate Repository. Repository Admin includes Operator; no Strand ACL or independent History/Resolve grant. Request key is Repository + Strand + Principal + Request ID.

| Case | Action | Expected result |
|---|---|---|
| P01 | Operator checkout and read current/historical versions including deleted content | Exact authorized content across all Repo Strands |
| P02 | Revoked Operator commit, result or resolve | Denied without terminal mutation or disclosure |
| P03 | Operator A commit, query/resolve own key | Authorized; result read-only, resolve can establish terminal |
| P04 | Operator B attempts A's result/resolve, including same Request ID | Denied for A's key; B's own key unaffected |
| P05 | Repository Admin explicitly targets A after A is revoked | Authorized query/resolve; accepted R2 can be recovered even after R3; no new acceptance |
| P06 | Pin R1 with Read, concurrent R2 | Continue exact R1 under continuing Read |
| P07 | Revoke Read during checkout/show/log/diff | Stop new batch admission at effective boundary, no complete marker; record admitted/in-flight bytes |
| P08 | A and B use same Request ID under own principals | Separate terminal records; resolving A never bars B |
| P09 | Revoke Repository Operator before effective commit/resolve or result disclosure | Denied; no new remote read admission, locally downloaded bytes retained |
| P10 | Repository-level Operator/Admin coverage of sibling/new Strand; other Repository denied; original key bound to exact Strand | Same Repo access as authorized, no cross-Repo disclosure, wrong Strand key never silently substituted |

F3-01: crash after durable full pending key but before any accepting send. Query absent returns UNKNOWN; owner Operator or Repository Admin resolve creates a durable unbound NOT_ACCEPTED barrier for exactly that key. Verify no fabricated candidate binding, no history advance, delayed original commit never accepts (including restart/verified restore); preserve old base/candidate, clear pending only on trusted matching terminal key. Existing bound terminal result retains binding, mismatch keeps pending. If accepted first, exact original input and revision required; race yields one terminal outcome. A different SSH identity cannot reinterpret pending; no authorized result or recovery evidence leaves pending. No prepare/registration needed. F3-02 design disposition: Write includes historical Read; scope Admin handles revoked writer; no independent history role.

Ignore expansion (P2): baseline .dotignore excludes an existing untracked T; remove/relax matching rule or delete rule file. status/diff and commit pre-send diagnostics name newly included paths and expose them machine-readably, include T in full effective candidate, and bind exact rule bytes; no extra mandatory prompt, add or selective commit. Compare still-ignored paths, tracked files matching new rule and a post-freeze change. Warn before sending even without prior diff; failure to verify rules/scan is not a valid candidate. All are unexecuted design oracles.

Approval note (2026-12-14): owner approved PR #3 and V0.9 scope; these oracles remain unexecuted. Earlier candidate language records review history.
