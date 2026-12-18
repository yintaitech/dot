
# Principal retirement for Dot v1.0.1

The user-facing Delete action retires a Principal, not its UUID, label, history,
old decisions, or audit records. There is no UUID reuse or public unretire
operation. Never run this migration automatically on service startup. Release
work here does not authorize changing a real Principal or deploying it.

## Contract and review gates

- Require an explicitly chosen target UUID and confirmation. Do not retire the
  remote caller, the DotWorks service identity, or identities still holding
  Repository grants. Active Authority management enrollments must be handled
  through the existing maintenance path, not silently stripped from the Web.
- Establish a stable ordering against role grants, ordinary-key changes,
  management re-enrollment, and access gates. Readers of archived history and
  scoped Admin recovery continue to recognize the retired UUID. Do not use an
  active-user predicate to validate the owner of stored receipts.
- Optional/negotiated capability and additive CLI contract, opt-in when using
  DotWorks. Existing v1.0.0 default operation must not mistake a partial
  upgrade for permission to retire or silently fall back to storage writes.
- Successful retirement and repeated retirement of the exact UUID converge.
  A lost result is not success until the intended identity is verified retired.
  Do not hide the target from reconciliation/audit or recycle its UUID.
- Keep the Authority v1.0.1 rollout and migration instructions separate from
  release. Do not publish before strict PostgreSQL/SSH and packaging CI;
  validate the published artifact identities before pinning DotWorks.
- DotWorks defaults to the active directory; a separate collapsed Retired Principals section shows retired UUIDs and labels, without credential management or grant actions. It must make a separate confirmation for retirement, keep its current
  service identity protected, reconcile uncertain results using the supported
  Dot command, and work without a retire control against v1.0.0.


## Deployment and rollback boundary

Before starting the v1.0.1 Authority, drain all old sessions, take a verified
backup, and apply `migrations/0006_principal_retirement.sql` as the existing
schema owner. Runtime/bootstrap must not be table owners. Startup does not
migrate. Do not start any v1.0.0 Authority against a database containing retired
Principals: the old binary does not enforce the new admission predicate.
If an upgrade is interrupted, keep admission closed; preserve the newer
database and use a fixed binary rather than discard retirement decisions.

The ordinary authorized-key file is not rewritten by retirement. Old SSH
public keys may remain in configuration; the retired UUID is refused by Dot
before protocol admission, and cannot be added back to repository ACLs.
A manager enrolled in the Authority management key file cannot be remotely
retired. Host maintenance should remove obsolete public keys separately.

## Discovering optional retirement support

Use `dot remote status --remote ADMIN_PROFILE --features principal_retirement --format json`
and require a complete authenticated `OK` with the exact `principal_retirement`
capability in its management response. Unchanged legacy status requests get
the unchanged capability set, including from a v1.0.1 Authority. On an
unsupported opt-in probe the new CLI attempts the legacy read-only status;
a validated legacy response confirms basic availability but never enables
retirement. An incomplete legacy status does not prove lack of support.
The retirement commands themselves require the advertised capability before
sending a mutation or requesting the retired directory, and the Authority
independently checks the gate. Old clients may still invoke their existing
commands against the new Authority. Do not expose a retire control when the
capability is absent or unknown.

The separate retired list includes canonical UTC `retired_at` and the
original administrator UUID `retired_by`, as recorded by PostgreSQL. These
fields do not appear in legacy active directory results. Repository grants
serialize through the Principal row; ordinary key publication and management
enrollment use the existing lock shared with retirement admission. Old
sessions cannot use a pre-retirement authentication step to begin a fresh
operation after retirement. Existing history continues to use the original
principal identity, not the active-account filter.

## Review evidence

[Strict CI 50213434307](https://github.com/yintaitech/dot/actions/runs/50213434307)
on `b578561245fc829fa5107317d09ae56d47206aa1` passed Foundation and Artifacts.

| Review | Evidence on that revision |
| --- | --- |
| R01 | Real PostgreSQL observed blocking in both grant/retirement orders. Authority image exercised concurrent local ordinary Key Add and management enrollment, and refused a new request on an already-authenticated ordinary SSH session after retirement. Retained old authorized key was refused. The subsequent C3 test separately exercises remote Key Add using the packaged Helper. |
| R02 | Verified public v1.0.0 CLI against candidate Authority and candidate CLI against the v1.0.0 Authority. Legacy response shape stays unchanged; explicit discovery refused both new operations against old Authority. DotWorks-side capability checks remain for the consumer PR. |
| R03 | Retired inventory returned UTC `retired_at` and actual actor `retired_by`; fixture independently checked the PostgreSQL subject and actor, and confirmed exclusion from active inventory. |
| R04 | Real PostgreSQL commit by the eventual retiree, exact pinned bytes, unchanged Revision and original acceptance, and authorized scoped Admin Result and Resolve; original UUID, label and stored context remain intact. |

Foundation: [154863287838](https://github.com/yintaitech/dot/actions/runs/50213434307/job/154863287838).
Artifacts: [154868082286](https://github.com/yintaitech/dot/actions/runs/50213434307/job/154868082286).
This is evidence, not release approval or a production deployment.
