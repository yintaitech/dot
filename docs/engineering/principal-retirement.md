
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

