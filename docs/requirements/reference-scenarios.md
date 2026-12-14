# Bead · Reference Scenarios

Version: V0.4 — Joint-review revision candidate
All fixtures are synthetic, deterministic and domain-neutral at the infrastructure layer. The notation below is logical, not CLI syntax or a persistence schema. Rn and Vn are illustrative labels, not mandated ID formats. Compare against an independent expected-state oracle, not a second Bead query alone. Each case uses the same six core concepts.

## S1 · Long-lived application state

Initial: repository P, strands S-A and S-B, each with state.json and notes.md. A trusted application decides domain legitimacy, manages external state and any shared business constraints, and submits candidates. Bead only checks its own access permission, baseline revision and storage integrity. A read-only subject has access only to S-A.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S1.1 | Initialize both strands | independent R1 states; stable identities |
| S1.2 | edit S-A state.json and add attachment.bin in one commit | S-A R2 only; exact asset bytes and metadata; S-B unchanged |
| S1.3 | S-B commits an asset containing the same application identifier as an S-A asset | S-B advances independently if Bead checks pass; Bead does not enforce domain uniqueness; application is responsible for that rule |
| S1.4 | two valid independent edits in different Strands | both accepted; no global version conflict |
| S1.5 | revoke Bead write permission before acceptance; separately test revocation after acceptance | acceptance follows reviewed Bead authorization ordering; no unauthorized acceptance; no retroactive rewriting |
| S1.6 | lost response after acceptance and repeat original identity | original result recovered; no new revision or duplicate transaction |
| S1.7 | unauthorized list/read/reference/result lookup | no protected bytes, metadata or existence disclosed |

R1 negative oracle: delay an original request before arrival, query absent identity (not terminal), race safe resolution against arrival, release delayed copy after terminal non-acceptance, restart and repeat. Only original acceptance or irreversible non-acceptance is safe; unresolved scope remains isolated. Verify authorized and unauthorized result access.

Negative variations: stale revision; mismatched request identity/input; asset integrity failure; remote disconnect; unauthorized cross-scope lookup. Q01-A: initial cross-Strand asset writes are unsupported. Test a single request modifying two Strands in the same Repository and across Repositories; reject both without any partial asset, revision or accepted-result effects. A single-Strand multi-asset transaction remains supported. Q02: external state coordination, cross-Strand dependency checks and shared business constraints belong to the application. Verify ordinary assets containing application control information are treated as ordinary content, not as conditions. Never substitute sequential commits for atomicity.

## S2 · Evolving agent memory

Initial: repository M, strands memory and research; memory contains facts.md V1 and open-items.json V1; research has sources.json. The app decides what is fact and what responsibility remains open. Stable historical references are generic, not a domain inference feature.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S2.1 | checkout memory R1; offline edit facts and leave open-items unchanged | no accepted history during editing |
| S2.2 | trusted commit with provenance referring to prior version | R2; facts V2, open-items V1; supplied provenance linked to correct transaction |
| S2.3 | correct facts using an exact old reference; preserve open-items | R3; facts V3; previous versions reproducible; independent research unchanged |
| S2.4 | concurrent stale update based on R1 | conflict or reviewed safe semantics; never overwrite R3 silently; local candidate retained |
| S2.5 | logical deletion of facts; read previous snapshot with authorization | current view excludes active facts; R1–R3 retain exact historical bytes |
| S2.6 | independent evaluator reads history and metadata | reproducible state; absence of reasons remains absent; no inference by Bead |

Negative variations: invalid historical reference, denied historical read, candidate refresh overwrite, corrupted content, archive/restore. R3: materialize only a subset of the fixed revision; delete one fully materialized file, simulate failed read/scan of another; reject ambiguous deletion and preserve all unmaterialized/out-of-scope assets. Compare A current-state only, B equivalent self-managed history and C Bead under W5; B/C share the oracle.

## S3 · Knowledge collections and authorized asset browsing

Initial: repository K, strands manuals and datasets; 200 text/structured/binary fixtures (seed fixed), two subjects with different read scopes. Include an ordinary binary fixture from W2; no GB-scale mandate.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S3.1 | create text, structured content and binary file in same transaction | exact versions accepted atomically |
| S3.2 | list a fixed R1 in bounded pages; concurrent commit creates R2 | complete, no duplicate or missing entries in R1; no silent drift |
| S3.3 | download old binary, compare R1/R2 | exact bytes; truthful added/modified/deleted diff; unsupported content-level diff identified |
| S3.4 | update one asset, incremental get/commit | unchanged content not unnecessarily retransmitted; full logical state matches oracle |
| S3.5 | revoke access during pagination/download; attempt cross-scope reference | no new unauthorized access per reviewed revocation contract; already delivered bytes not recalled |
| S3.6 | interrupt ordinary-file upload, corrupt or remove historical fixture in test copy | no partial accepted revision; corruption detected; no substitution of current content |
| S3.7 | backup, then revoke access, accept X and establish terminal non-acceptance for Y; restore old point | R2: no revoked access reactivated, no X/Y replay, no missing history presented as continuous; resume only after trustworthy reconciliation of current permissions, terminal results and history; otherwise isolate affected scope and report gap/unknown |

Negative variations: stale cache, unknown outcome, unauthorized digest, invalid continuation, unavailable content, unsupported preview, malformed request and unsupported version. Consumer rendering is outside Bead; generic retrieval must provide machine-readable distinctions without leaks.

## Cross-cutting test protocol

Use fixed seed and independent fixture manifest of identities, byte digests, version relationships, expected permissions and accepted transactions. Exercise failure before/during/after acceptance, lost response, concurrent stale state, invalid input, permission change, storage corruption, restart and backup. Record exact build, environment, workload and observed authority outcome. For security failures test both existing and nonexistent unauthorized resources; avoid exposing the oracle data to the unauthorized caller. For performance use SRS W1–W5 with preapproved thresholds. These scenarios are design artifacts, not test results.
