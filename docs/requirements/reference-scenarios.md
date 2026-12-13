# Bead · Reference Scenarios

Version: V0.1 — Draft
All fixtures are synthetic, deterministic and domain-neutral at the infrastructure layer. The notation below is logical, not CLI syntax or a persistence schema. Rn and Vn are illustrative labels, not mandated ID formats. Compare against an independent expected-state oracle, not a second Bead query alone. Each case uses the same six core concepts.

## S1 · Long-lived application state

Initial: repository P, strands S-A and S-B, each with state.json and notes.md. A shared source identifier K may be claimed at most once; a separately authorized eligibility condition E is initially true. A trusted application decides domain legitimacy and submits candidates. A read-only subject has access only to S-A.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S1.1 | Initialize both strands | independent R1 states; stable identities |
| S1.2 | edit S-A state.json, add attachment.bin, claim K and update related state atomically subject to E | S-A R2 only; K held once; exact attachment and metadata; S-B unchanged |
| S1.3 | S-B attempts same K | explicit conflict; no S-B revision or partial claim |
| S1.4 | two independent edits with different keys | both may be accepted; no global version conflict |
| S1.5 | revoke E or authorization before acceptance; separately test revocation after acceptance | acceptance follows reviewed ordering; no invalid acceptance; no retroactive rewriting |
| S1.6 | lost response after acceptance and repeat original identity | original result recovered; no new revision or duplicate claim |
| S1.7 | unauthorized list/read/reference/result lookup | no protected bytes, metadata or existence disclosed |

Negative variations: stale revision; incomplete required dependency; mismatched request identity/input; related-state update failure; remote disconnect; unauthorized cross-scope lookup. Q01-A: initial cross-Strand asset writes are unsupported. Test a single request modifying two Strands in the same Repository and across Repositories; reject both without any asset, revision, related-state or shared-claim effects. A single-Strand multi-asset transaction remains supported; shared conditions and cross-Strand read dependencies are separate requirements. Never substitute sequential commits for atomicity.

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

Negative variations: invalid historical reference, denied historical read, candidate refresh overwrite, corrupted content, archive/restore. Compare a current-state-only application with equivalent Bead integration, count app-owned history structures and failure handling.

## S3 · Knowledge collections and authorized asset browsing

Initial: repository K, strands manuals and datasets; 200 text/structured/binary fixtures (seed fixed), two subjects with different read scopes. Include a large binary fixture from W2.

| Step | Operation | Expected authoritative result |
|---|---|---|
| S3.1 | create text, structured content and binary file in same transaction | exact versions accepted atomically |
| S3.2 | list a fixed R1 in bounded pages; concurrent commit creates R2 | complete, no duplicate or missing entries in R1; no silent drift |
| S3.3 | download old binary, compare R1/R2 | exact bytes; truthful added/modified/deleted diff; unsupported content-level diff identified |
| S3.4 | update one asset, incremental get/commit | unchanged content not unnecessarily retransmitted; full logical state matches oracle |
| S3.5 | revoke access during pagination/download; attempt cross-scope reference | no new unauthorized access per reviewed revocation contract; already delivered bytes not recalled |
| S3.6 | interrupt large-file upload, corrupt or remove historical fixture in test copy | no partial accepted revision; corruption detected; no substitution of current content |
| S3.7 | backup and restore a declared point | exact historical states, transaction results and relevant state restored; no incompatible point mixture |

Negative variations: stale cache, unknown outcome, unauthorized digest, invalid continuation, unavailable content, unsupported preview, malformed request and unsupported version. Consumer rendering is outside Bead; generic retrieval must provide machine-readable distinctions without leaks.

## Cross-cutting test protocol

Use fixed seed and independent fixture manifest of identities, byte digests, version relationships, expected permissions and accepted transactions. Exercise failure before/during/after acceptance, lost response, concurrent stale state, invalid input, permission change, storage corruption, restart and backup. Record exact build, environment, workload and observed authority outcome. For security failures test both existing and nonexistent unauthorized resources; avoid exposing the oracle data to the unauthorized caller. For performance use SRS W1–W5 with preapproved thresholds. These scenarios are design artifacts, not test results.
