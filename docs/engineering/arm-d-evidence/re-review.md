# ARM-01D re-review: Principal matrix and ordinary key cap

Measured source [`51dce1923980aaae6bf93f4b7b17560740ecd47b`](https://github.com/yintaitech/dot/commit/51dce1923980aaae6bf93f4b7b17560740ecd47b),
[CI 49923099432](https://github.com/yintaitech/dot/actions/runs/49923099432),
[Artifacts 153872275083](https://github.com/yintaitech/dot/actions/runs/49923099432/job/153872275083)
and [Foundation 153866695436](https://github.com/yintaitech/dot/actions/runs/49923099432/job/153866695436).
The review diagnostics snapshot and historical runs remain linked in
[prior results](results.md). The new [A01–A18 matrix](traceability.md)
marks unexecuted cases as PARTIAL/NOT_RUN; a successful measured run is
not blanket closure of every gate.

Physical fixture: pg=17.12 (Debian 17.12-1.pgdg12+1) pg_stats=top filesystem=ext4 cpu=4 arch=x86_64 trials_per_size=20. Nearest-rank p95, inclusive
fresh CLI wall time excluding Docker exec startup; SSH bytes are verified
plaintext pipe edges, not encrypted network bytes. All data was synthetic.

## A17 rerun

120/120 exact SQL rows, one real SSH and balanced endpoints on each call.
The catalog statement count includes its authorization checks per
protected frame (no per-Strand RPC, not constant total SQL).

| Operation | Rows | Wall p50/p95 (ms) | SSH RX/TX (B) | CLI/server RSS p95 (KiB) | Actual PG calls p95 |
|---|---:|---:|---:|---:|---:|
| namespace | 1,000 | 220.82/223.17 | 306,731 / 209 | 13,688 / 14,516 | 18 |
| namespace | 10,000 | 310.66/318.06 | 3,069,942 / 209 | 34,252 / 29,808 | 60 |
| repository | 1,000 | 234.47/238.98 | 887,949 / 446 | 17,144 / 17,260 | 27 |
| repository | 10,000 | 556.78/568.35 | 8,871,561 / 446 | 91,192 / 63,660 | 149 |
| catalog | 1,000 | 252.91/258.52 | 970,729 / 296 | 14,712 / 16,880 | 137 |
| catalog | 10,000 | 599.95/611.38 | 9,692,397 / 296 | 42,940 / 31,788 | 1,068 |

## R01: maximum and representative Principal pages

**80/80** independent fresh invocations, 20 per size/format, plus four
exact cursor follow-ups. Each returned label was 1,024 bytes before JSON
escaping (U+0001); every ID, display label, ordering and exclusive cursor
matched the SQL oracle. JSON and JSONL both completed; no output exceeded
32 MiB. A requested 4,097 limit exited 2 before any SSH send or accepting
SQL. Every measured invocation has one ordered page query and one page
SSH session **plus one distinct capability SSH session**, two total. No
per-Principal query/RPC. The classified PG counts below include the
actual capability, binding and role checks rather than inventing a
single-command/one-session claim.

| Page | Format | OK/attempted | Wall p50/p95 (ms) | CLI/server RSS p95 (KiB) | SSH RX/TX p95 (B) | PG page / role / capability / binding / other p95 |
|---:|---|---:|---:|---:|---:|---:|
| 1,000 | json | 20/20 | 562.10/628.22 | 53,584 / 36,076 | 6,221,226 / 492 | 1 / 106 / 104 / 2 / 2 |
| 1,000 | jsonl | 20/20 | 569.54/661.01 | 53,356 / 35,952 | 6,221,226 / 492 | 1 / 106 / 104 / 2 / 2 |
| 4,096 | json | 20/20 | 977.31/993.45 | 178,808 / 101,032 | 25,476,721 / 492 | 1 / 400 / 398 / 2 / 2 |
| 4,096 | jsonl | 20/20 | 978.40/992.60 | 177,924 / 101,172 | 25,476,721 / 492 | 1 / 400 / 398 / 2 / 2 |

## 100 active ordinary keys per Principal

R02 owner decision: both root-local and remote ordinary-key writers share
the same locked capacity decision. Actual remote 99→100, both lanes'
distinct 101st-key rejection (no write), exact repeat at cap, revoke and
replacement, other-Principal independence, and concurrent local/remote
writes all passed. A historical 101-key binding stayed readable and
revocable, remained blocked for distinct adds after only one revoke,
and was not truncated or auto-removed. The whole Authority has no new
count cap and management enrollment is unchanged. Exact race:
winner=a local_status=OK remote_status=LIMIT_EXCEEDED persisted_keys=100.

Five trials per row, cap-compliant datasets. The earlier same-Principal
97,539-key read-only outcome remains historical **pre-cap** evidence,
not an admissible newly created population. Updated global near-limit
registry: type=upper target_key_rows=100 total_synthetic_key_rows=97539 key_file_bytes=16777073 starting_audit_bytes=0.
Near-limit audit: type=audit target_key_rows=0 total_synthetic_key_rows=0 key_file_bytes=365 starting_audit_bytes=16711450.

| Operation | Target rows | Wall p50/p95 (ms) | CLI/server/helper RSS p95 (KiB) | Digest / sudo-check / sudo-launch counts p95 |
|---|---:|---:|---:|---:|
| status | 0 | 537.80/539.65 | 11,056 / 12,728 / 0 | 5 / 5 / 0 |
| list_empty | 0 | 1161.50/1172.62 | 11,008 / 12,852 / 11,400 | 12 / 10 / 1 |
| add | 1 | 1164.40/1168.24 | 10,772 / 12,656 / 11,016 | 12 / 10 / 1 |
| revoke | 1 | 1168.91/1180.06 | 10,908 / 12,560 / 10,888 | 12 / 10 / 1 |
| list_representative | 100 | 1164.71/1168.49 | 11,248 / 12,972 / 11,432 | 12 / 10 / 1 |
| list_upper | 100 | 1346.12/1366.69 | 10,968 / 12,596 / 107,272 | 12 / 10 / 1 |
| list_audit | 0 | 1389.57/1403.72 | 11,084 / 12,724 / 16,132 | 12 / 10 / 1 |

Global near-limit key-list dispatcher management lock hold p50/p95:
65.140/66.447 ms (n=60); near-limit audit helper
management lock hold p50/p95 243.459/245.552 ms (n=5).
Near-limit audit scan 227.452/229.381 ms and
backing reservation 0.021/0.081 ms p50/p95.
The key cap does not remove the work of parsing an Authority's global
file. R02 digest/sudo and concurrent-throughput tuning, and R03 catalog
SQL-per-frame tuning, remain follow-up; no check was cached or weakened.

## Revocation, lost reply and pinned consumer

Backpressured real 10k-stream evidence: {"admitted_bytes": 3735552, "advertised_bytes": 8870451, "revoke_wall_ms": 61.073, "ssh_exit": 5, "terminal_absent": true}.
Independent SQL/file oracles confirmed accepted Namespace, Repository
and ordinary-key changes despite deliberately unobserved terminals;
the retained C1 test provides independently confirmed Principal
creation under the same terminal-loss condition. The standalone
consumer executed the exact DW-02 pinned B CLI to create/find via
management, verify the initial Admin in SQL, and separately fetch via
ordinary SSH. Its C-enabled management status incompatibility remains
intentional; no actual private DotWorks adapter or browser was run.

No tagged release, registry publication, production, external RDS,
120k acceptance or Longitudinal. None of this activates E5.4.


## Earlier failed attempts and remaining diagnostic uncertainty

The two earlier Artifacts runs [49835083755](https://github.com/yintaitech/dot/actions/runs/49835083755) and [49836883454](https://github.com/yintaitech/dot/actions/runs/49836883454) each stopped before ARM-D when the host-local revoke fixture got three consecutive pre-mutation RETRYABLE / 8 results. The current run confirmed both revoke scenarios on attempt 1, with zero retries, and the original stale-enrollment safety assertions passed. It did not reproduce the contention, so actual earlier lock ownership and root cause remain unconfirmed; the fixture now logs kernel lock ownership on typed contention without changing retry or production behavior.

# ARM-01 A01–A18 traceability

This matrix follows [ARM-01 §6](../../dd/ARM-01-authority-remote-management.md#6-acceptance-and-delivery-gates). It records executed evidence, not a claim that unexecuted subcases passed.

* **R**: PR #35 source [51dce1923980aaae6bf93f4b7b17560740ecd47b](https://github.com/yintaitech/dot/commit/51dce1923980aaae6bf93f4b7b17560740ecd47b), [real CI run 49923099432](https://github.com/yintaitech/dot/actions/runs/49923099432), [Artifacts log](https://github.com/yintaitech/dot/actions/runs/49923099432/job/153872275083), and [Foundation log](https://github.com/yintaitech/dot/actions/runs/49923099432/job/153866695436). Named markers below refer to those exact logs.
* **P**: [prior recorded ARM-D series](results.md), source 6c63ba6, [run 49826560241](https://github.com/yintaitech/dot/actions/runs/49826560241). This report remains archived. C3 source 89126e9 and [run 49813464120](https://github.com/yintaitech/dot/actions/runs/49813464120) are historical evidence; the C1–C3 fixtures run again in R.

| ID | Status | Actual evidence and explicit gaps |
|---|---|---|
| A01 | PASS | R Artifacts DOT_ARM_B_REAL_PG_TLS_SSH and DOT_ARM_D_CONSUMER_WORKFLOW: real Namespace created, looked up by new UUID and name, and independently observed with SQL. |
| A02 | PASS | R Artifacts same B and pinned-consumer markers: actual Repository created with exact returned ID and initial Admin, with independent SQL verifying the exact row and grant. |
| A03 | PASS | R Artifacts DOT_ARM_B_REAL_PG_TLS_SSH and DOT_ARM_D_INVENTORY: valid empty filtered list, missing filter refusal, deterministic complete ordering, 120/120 exact trials and one SSH each. |
| A04 | PASS | R Artifacts B marker, DOT_ARM_C1_WIRE binding and DOT_ARM_C3_REVIEW_POLICY: distinct Operator/Admin and transport lanes, protected config denied to ordinary UID, crafted Principal management wire request on ordinary lane and ordinary UID helper use denied. |
| A05 | PARTIAL | R Artifacts B and DOT_ARM_C3_ORDINARY_KEY markers: independent keys for same Principal, cross-lane collisions refused, and ordinary login does not change management enrollment. Root grant/revoke is a host-local command. Not every crafted wire representation of remote enrollment was exercised on the C-enabled image. |
| A06 | PARTIAL | R Artifacts B fixture list-none and ungranted_catalog_refused=true: management-admin Principal without a Repo grant lists role none, its ordinary Catalog denies, SQL shows no implicit grant. Same ungranted manager was not subjected to every ACL/history/read/write command. |
| A07 | PASS | R Artifacts B atomic_rollback=true and suppressed_writes_rejected=true: injected grant fault and silent trigger suppression do not commit a partial Repo/Admin pair; healthy pair independently verified. |
| A08 | PARTIAL | R Artifacts DOT_ARM_C1_REAL_NONROOT_PRINCIPAL: checked insert and zero automatic Repo grants, suppression and rewrite rolled back. Cross-Namespace catalogue separation exercised; no separate same-name Repo creation across both namespaces in this ARM-D pass. |
| A09 | PASS | R Artifacts DOT_ARM_C3_ORDINARY_KEY: actual ordinary SSH admits key after remote add and denies a new connection after revoke, exact repeat add/revoke and cross-lane/foreign-target conflicts verified. |
| A10 | PASS | R Artifacts DOT_ARM_C3_REVIEW_MUTATION_FAULTS and DOT_ARM_C3_REAL_KEY_HELPER: private input rejected, no raw key reply, selected mutation at directory/audit fsync EIO reports UNKNOWN, SIGKILL after rename and restart fence, and independent offline root reconcile/revoke. No claim of cutting already admitted ordinary sessions. |
| A11 | PARTIAL | R Artifacts DOT_ARM_C3_REVIEW_ENROLLMENT, DOT_ARM_D_REVOKED_STREAM and DOT_AUTHORITY_IMAGE_RECREATED: actual live old enrollment revoked and suppressed after same-key re-enrollment; ordinary state unchanged; in-flight bytes measured; intact-config replacement keeps original receipt and rows. **NOT RUN:** stale-backup restoration with disabled management and fresh re-enrollment from the restored state, or the combined last-manager restore scenario. |
| A12 | PASS within the tested terminal-loss boundary | R Artifacts DOT_ARM_C1_WIRE dropped-ssh-reply, DOT_ARM_D_TERMINAL_ABANDONED, DOT_ARM_D_TERMINAL_SQL and DOT_ARM_D_TERMINAL_KEY. The observing client intentionally abandons each real Namespace, Repo, Principal and ordinary-key mutation after stream begin, without observing terminal or replaying; independent SQL/key-file oracles verify accepted state. Does not claim the server never attempted to send abandoned terminals. |
| A13 | PARTIAL | R Artifacts DOT_ARM_C2_POLICY, DOT_ARM_C3_REVIEW_POLICY, DOT_ARM_C3_REVIEW_SUPERVISION, DOT_ARM_C1_WIRE and DOT_AUTHORITY_IMAGE_PG_SSH_SMOKE: commands/args/exec, ordinary UID, wrong digest, wrong peer, ancillary FDs and several malformed/gated requests rejected. The complete SSH PTY/forwarding/subsystem/environment and helper symlink/hardlink/path/DB input matrix was **not run**; ordinary workspace link tests do not replace it. |
| A14 | PARTIAL | R Artifacts DOT_ARM_C1_WIRE binding, DOT_ARM_C3_AUTH_RECHECK, DOT_ARM_C3_REVIEW_ENROLLMENT and B role-closure tests: wrong Authority/Activation, selected DB endpoint, role closure and retired credentials rejected; legitimate lanes verified. A separate signed alternate cluster under the same CA and crafted exact protected manager metadata were not independently exercised end-to-end. |
| A15 | PASS, regular regression | R Foundation E5C_IDENTITY_FIXTURE, E5C_CLI_OUTPUT_CONTRACT, SCENARIO_S1_SUBSET–SCENARIO_S4_SHORT_SUBSET, E5B_SAME_CLUSTER_REAL_RESTART, regular role/SSH and succession tests; R Artifacts DOT_AUTHORITY_IMAGE_RECREATED and DOT_ARM_C3_REAL_KEY_HELPER. Existing ordinary operation/authorization and original receipts retained. Longitudinal not executed. |
| A16 | PASS, standalone synthetic consumer | R Artifacts DOT_ARM_D_CONSUMER_WORKFLOW and DOT_ARM_D_CONSUMER_PIN: real separately built DW-02 B CLI in separate fresh client containers, exact create/find and Admin grant checked in SQL, ordinary read on separate SSH lane; no Authority or DB credential mounts. No private DotWorks adapter/UI run. |
| A17 | PASS within 1k/10k scope | R Artifacts DOT_ARM_D_INVENTORY and DOT_ARM_D_SERIES: 120 fresh exact SQL/SSH trials with one session, byte balance, statement growth, RSS and p50/p95. No 120k or browser SLA claim. |
| A18 | PARTIAL | R Artifacts DOT_ARM_D_PRINCIPAL, DOT_ARM_D_REVOKED_STREAM, DOT_ARM_C3_AUTH_RECHECK and B tests: requested Principal 4,097 refused before SSH, wrong scope/lane and stale credentials refused, interrupted stream no terminal, output failure not success. Foundation exercises protocol checksum/control failures. **NOT RUN:** actual inventory/catalog cap+1 at production limits and full live status/exit crosswalk across every boundary combination. |

A PARTIAL row does not close the requirement. No reduction in validation
or production/E5.4 activation is implied. R02 key-lane digest/sudo cost and
concurrent-operation performance, and R03 Catalogue frame authorization
SQL costs, remain separate follow-up work. No caching, weaker validation,
or runtime optimization is part of this acceptance revision.
