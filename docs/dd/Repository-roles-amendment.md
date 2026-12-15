# Repository authorization simplification — candidate

Owner decision 2026-12-15: use exactly Repository Admin and Repository Operator (经营者), no Strand-granular ACL in the first release. This is a narrowly scoped change to the previously frozen three-level Strand model. Review the updated Definition/SRS/HLD/DD and actual implementation together. DotHub remains a future management/UX layer; Dot remains the authority that enforces authorization.

| Operation | No grant | Operator | Admin |
|---|---|---|---|
| Discover authorized Repository/Strands, read current and exact historical assets, verify, checkout/update | Denied | All Strands in Repo | All |
| Create Strand (atomic Genesis) and commit | Denied | All Strands in Repo | All |
| Result/resolve own original key | Denied | Own, exact scope | Own, exact scope |
| Result/resolve another owner | Denied | Denied | Explicit owner, exact scope |
| List, add, change or revoke Repository grants | Denied | Denied | Same Repo |
| Bootstrap new Repository / register Principal or SSH credential | Host operator only | Denied | Denied through remote interface |

One row per (Repository, Principal), role code 2/operator or 3/admin, absent row deny. Immutable IDs, existing SSH Principal, current/history visibility, every prior trust/transaction/ownership binding remain unchanged. All existing and future Strands are covered immediately by the Repository grant; no separate ACL row on creation. No automatic escalation or implicit grants across repositories; authorization is rechecked at admission and before every bounded output and accepting mutation. Revoking a Repository grant denies all remote operations in that Repository, not local bytes already obtained. Admin→Operator retains ordinary read/write/create and own request recovery, removes ACL administration and other-owner recovery. Repository exclusive lock serializes ACL changes and Strand creation against shared-parent operations; ordinary different-Strand commits remain independently concurrent. No cross-Strand transaction or global head. An Admin cannot downgrade its own grant to Operator or revoke itself, even if another Admin exists; reject before mutation with DENIED_OR_UNAVAILABLE. For handover, grant another Admin and let that Admin change the original principal. Offline trusted disaster recovery may still clear grants.

## Migration and rollout boundary

Use new explicit 0003 migration; do not rewrite original 0001/0002. Close admission and fence/drain all old authority sessions. If *any* old Strand grant remains, migration fails atomically before copying or dropping tables; no automatic promotion of formerly narrow grants, no silent discard. Operator must review the old records and independently decide documented revocation/explicit new Repository grant before migration. Once legacy direct grants are explicitly disposed of, existing Repository Admin memberships migrate exactly; no new Operator grants inferred. No real deployment or existing grants modified by this PR. Old admin protocol grant/read/write/Strand selector is invalid with the new server; new binary returns operator/admin roles only, no silent compatibility mapping. Coordinated client/authority/schema upgrade required. Data/history/commitment/original request keys unchanged.

Controlled-loss restoration is now Repository-granular for authorization: if any Strand in a Repository is quarantined or permissions cannot be independently re-established over the complete Repository, withhold **all** covering Repo grants, not just Admin. No partial Strand grant fallback; reopen other independently verified Repositories, isolate the affected one for trusted offline maintenance until the whole authorized scope is verified. No false terminal, no cross-lineage rebind/replay, no weakening of prior fencing.

## CLI and follow-up

```sh
dot admin grant --repository R --principal P --role operator
dot admin grant --repository R --principal P --role admin
dot admin list --repository R
dot admin revoke --repository R --principal P
dot strand create --repository R --name CUSTOMER
dot strand list --repository R
```

The existing Strand checkout/commit syntax, transaction and history scope remain unchanged. Repository-level clone is a separate subsequent candidate (see [Repository collection](Repository-collection.md)): owner clarified that a business Agent must have all customer information locally for autonomous cross-customer search. A full Repo clone should materialize independently pinned, complete authorized Strand workspaces and provide a Repository-scoped synchronization entry point; there is no new Repo-global atomic revision. Candidate acceptance: capture explicit stable Strand IDs and exact Revision IDs from the catalog; verify same-name customers are not conflated, concurrent head changes never silently repin, and interrupted/partial download is visibly incomplete rather than telling the Agent no matching customer exists. Provide a complete local read-only search view of all customers alongside the single selected writable Strand; no automatic write access to siblings in its sandbox. Design explicit consistency, partial-failure/dirty/pending behavior, newly added customers, local data retention after revocation, path and resource limits before implementation. Do not add it in this ACL change.

Independent review must confirm new migration negative/positive tests, cross-Repo denied operations, Operator repository-wide/current-and-future Strand access, non-escalation, owner-bound terminal recovery, admin downgrade to Operator, revoke-before-accept and every-frame revoke tests. Retain original P01–P10 historical results as evidence for their earlier contract; new tests exercise the changed contract. No automatic closure of formal Must or longitudinal gate.
