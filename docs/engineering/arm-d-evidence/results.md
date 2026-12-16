# ARM-01D joint acceptance results: historical pre-cap run

This archived run preceded the 100-active-ordinary-keys-per-Principal admission rule. Its 512- and 97,539-key single-Principal registries were synthetic read-only profiles; those key counts cannot be newly admitted for one Principal under the current contract. The later re-review report records cap-compliant results.

**Result: measured scope passed; ready for independent review.** The
measurements are from immutable PR code commit
[`6c63ba6`](https://github.com/yintaitech/dot/commit/6c63ba6), [CI
#49826560241](https://github.com/yintaitech/dot/actions/runs/49826560241),
[raw Artifacts job](https://github.com/yintaitech/dot/actions/runs/49826560241/job/153529909798).
Foundation passed in 8m41s; Artifacts passed in 11m06s. This report-only
commit does not change the measured code, fixture, or contract.

Environment: disposable Ubuntu 24.04 GitHub runner, Linux x86_64, 4
logical CPUs, ext4, actual Bookworm OpenSSH/sudo and PostgreSQL 17.12 with
TLS. Environment, sample, summary and completion markers are all in the
raw job. Wall time is the fresh Dot CLI process lifetime including its
SSH subprocess, excluding Docker exec overhead. RSS values are **KiB**
from each measured Linux Dot process; server/CLI columns are p95 of
per-invocation peaks. All p95s use nearest rank. SSH counts are plaintext
bytes exactly at the SSH process pipe edges, verified in both directions,
not encrypted TCP packet counts. PostgreSQL counts are actual top-level
statements attributed to the constrained login and execution roles, not a
static estimate or just the single set query. Fixtures use long synthetic
names, exact fixed heads, no clone/workspace/asset content downloads.

## A17: complete 1k/10k catalogue and inventory

All **120/120** fresh invocations matched every independently queried SQL
row, had exactly one real SSH Authority session, and had balanced
endpoint bytes. There were 20 samples per row below.

| Operation | Rows | Wall p50 / p95 (ms) | SSH RX / TX (B) | CLI / server peak RSS p95 (KiB) | PG statements |
|---|---:|---:|---:|---:|---:|
| Namespace inventory | 1,000 | 206.282 / 209.942 | 306,731 / 209 | 13,688 / 14,448 | 18 |
| Namespace inventory | 10,000 | 279.364 / 285.211 | 3,069,942 / 209 | 34,252 / 30,064 | 60 |
| Filtered Repository inventory | 1,000 | 217.190 / 220.165 | 887,949 / 446 | 16,888 / 17,196 | 27 |
| Filtered Repository inventory | 10,000 | 492.886 / 509.175 | 8,871,561 / 446 | 92,080 / 63,572 | 149 |
| Ordinary Repository Catalog | 1,000 | 223.195 / 227.391 | 970,729 / 296 | 14,968 / 16,972 | 137 |
| Ordinary Repository Catalog | 10,000 | 503.329 / 514.192 | 9,692,397 / 296 | 42,232 / 30,952 | 1,068 |

Statement counts were stable within each cohort. There is no per-Strand
RPC: the measured session count remains one. Total SQL work is **not
constant**; protected frame/database authorization contributes growth.
Individual management guard hold p50/p95: 10k Namespace 0.161/0.383 ms
(n=1,040), 10k Repository 0.159/0.239 ms (n=2,820). These are actual lock
holds, not queue wait; occasional capture holds were longer (see raw
series). No claim at 120k or in another deployment environment.

**Revocation under backpressure:** management inventory advertised
8,870,451 bytes; only 3,670,016 data bytes were admitted after the client
held the reply open. The legitimate local revocation completed in
47.756 ms, SSH exited 5, and no verified END was received. Fresh
re-enrollment restored the full 10k query without attributing success to
the interrupted stream. Already-admitted bytes are not retroactively
withdrawn.

## C1 maximum Principal page

Both JSON and JSONL returned exactly 4,096 worst-escaping 1,024-byte
labels on the first page, and the exact SQL-confirmed 4,097th row on the
tail. Each format’s exclusive `next_after` matched SQL; both terminal
cursors were empty. Combined CLI output was 53,030,680 bytes across the
four commands. The two 4,096-row observations (one each) were 867.532 ms
and 882.013 ms wall, with client peaks 177,300 and 177,400 KiB and server
peaks 100,516 and 100,716 KiB. These are single observations, **not**
capacity latency percentiles. Each command independently observed two
SSH sessions (capability probe and the page).

## C3 ordinary keys and custody audit

The packaged key lane did **not** advertise its capability on an actual
start without the persistent audit mount, while the independent Principal
capability remained available. Real C3 baseline cases and fault injection
also reran in this job: exact sudo policy, wrong digest/lane/args denial,
descriptor closure/cancel/reap, logical cap refusal, EIO at both fsync
boundaries, killed-after-rename UNKNOWN and restart fence, original
enrollment revocation/re-enrollment, and offline emergency revoke. The
inherited local revocation race observed zero explicit pre-mutation
RETRYABLE refusals; both original local revokes returned 0/OK. Raw markers
distinguish durability-fault injection from the external killed-process case.

Five independent trials each. List scope is one exact Principal; on the
empty cases the selected Principal has no keys, though the baseline
ordinary registry still contains other fixture keys. Count columns were
constant in each cohort and include capability probes and protected
response frames. Status uses one SSH session; the key operations use two.

| Command / fixture | Target rows | Wall p50 / p95 (ms) | CLI/server/helper RSS p95 (KiB) | SHA-256 package checks | sudo policy checks + launches |
|---|---:|---:|---:|---:|---:|
| Status | — | 472.420 / 476.183 | 10,956 / 12,656 / — | 5 | 5 + 0 |
| List, empty selected Principal | 0 | 1,009.550 / 1,017.897 | 11,100 / 12,528 / 11,144 | 12 | 10 + 1 |
| Add | 1 | 1,015.718 / 1,019.609 | 11,068 / 12,656 / 11,016 | 12 | 10 + 1 |
| Revoke | 1 | 1,012.993 / 1,019.745 | 11,040 / 12,540 / 11,016 | 12 | 10 + 1 |
| List, representative registry | 512 | 1,063.190 / 1,076.837 | 11,640 / 13,936 / 12,424 | 13 | 11 + 1 |
| List, near-16-MiB registry | 97,539 | 13,911.207 / 13,962.126 | 131,320 / 159,412 / 166,352 | 233 | 231 + 1 |
| List, healthy near-16-MiB audit | 0 | 1,208.203 / 1,235.697 | 10,980 / 12,688 / 16,112 | 12 | 10 + 1 |

Registry bytes: 88,429 for the representative fixture; 16,777,073 for
the upper fixture. The large list is a measured slow edge, not a latency
promise: one operation triggered 231 sudo policy checks because of the
current protected framing. No check was cached or weakened. Healthy
near-limit audit started at 16,711,450 bytes: scan p50/p95 189.763/222.334
ms; backing reserve p50/p95 0.018/0.050 ms. Individual management guard
hold p50/p95 for upper list: dispatcher 54.110/56.359 ms (n=1,165),
helper 151.206/153.593 ms (n=5). Near-limit audit: dispatcher
54.223/55.802 ms (n=60), helper 202.932/235.472 ms (n=5). The 200 ms guard
budget bounds acquisition, not observed hold time after it is acquired.
These small key series are descriptive, not a fleet capacity result.
Concurrency safety was exercised by explicit revocation and fencing; a
concurrent throughput percentile is not claimed.

## Compatibility and boundaries

The independently compiled DW-02 pinned B CLI
`4d2f2a83ee2fe8e0c226d97cf5a3393924506d17` completed the expected
10k machine inventory and Catalog calls against C Authority. Its C-enabled
management-status check correctly reported incompatibility; upgrade the
management CLI before enabling C capability consumers. Tests did not run
the private DotWorks adapter or UI, and make no browser latency claim.

Earlier PR runs were not counted as this acceptance sample. Run
[49818798708](https://github.com/yintaitech/dot/actions/runs/49818798708)
completed all 120 inventory measurements then stopped at a duplicate
synthetic namespace seeding attempt in the next phase.
[49823229540](https://github.com/yintaitech/dot/actions/runs/49823229540)
passed Foundation but stopped at the inherited C3 race’s unspecific
`jq false`; the original result could not distinguish the local revoke
status. The final run above added exact status diagnostics, allowing
retries only for an explicit rc 8/RETRYABLE pre-publication guard
refusal, and used none. Stale enrollment and no-terminal assertions
remained mandatory.

No deployment, publish, formal tag, external RDS, 120k data scale or
Longitudinal. Stop at independent review; E5.4 is a separate gate.
