# ARM-01C · Principal and ordinary SSH key administration

**Proposed threat design only, for independent security review.** Baseline:
ARM-01 V0.2 ([PR #27](https://github.com/yintaitech/dot/pull/27)) and accepted
ARM-01B ([PR #30](https://github.com/yintaitech/dot/pull/30), merged
`4d2f2a83ee2fe8e0c226d97cf5a3393924506d17`, including Restore-01).
This document authorizes no helper implementation, packaging installation,
credentials, deployment, DotWorks changes, ARM-01D or E5.4. Numbers below are
proposed bounds, not measurements.

## 1. Scope and trust

A separately deployed DotWorks or other management client needs Principal UUID
creation/paging and management of **ordinary SSH keys** using the existing
pinned Dot CLI + SSH interface. It needs no database credentials, privileged
client binary, shared filesystem, Unix socket endpoint, or server access.
Ordinary Repository access remains a second independently authenticated
profile with its own Repository role; an inventory role is not a grant.
DotWorks keeps its approval/audit policy and compares its two profiles'
Principal, serving Authority/Activation and host trust as in ARM-01 §2.1.

| Actor | May do | Does not get |
|---|---|---|
| Ordinary client / `dot` UID | Existing scoped Repository operations | Management operations, helper launch, management config, any key registry write |
| Authenticated Authority Admin over `dot-admin` | Create/page Principals, add/list/revoke an ordinary key for an exact Principal, existing ARM-01B operations | Shell, arbitrary SQL, ordinary-role impersonation by adapter, management enrollment/revocation, access to private keys or host paths |
| Host-local trusted root | Existing local principal/key maintenance, management enrollment/revocation and offline recovery | No new remote root or generic wrapper |
| One-shot helper running as local root | Read exact trusted config and verify authority/actor/target; read or atomically publish the designated ordinary key registry | Public listener, business/asset operations, DB mutation or arbitrary query, edits to management membership, SSH daemon/sudo config, or any caller-selected file |

**Threats in scope:** a malicious but authenticated manager sends malformed or
ambiguous input, tries to widen an ordinary-key operation, bypasses order or
size limits, races revocation/file replacement, or withholds a reply;
an ordinary client attempts the management route; an untrusted local process
without the management UID tries the launcher, descriptor inheritance, paths,
or credential spoofing. Also in scope: accidental wrong TLS database or PG
role, loss of a reply, restart, stale restore, and interrupted publication.

**Limit:** ARM managers are trusted global administrators; adding an ordinary
key for an existing Principal can indirectly confer that Principal's ordinary
access. The trusted forced command and dispatcher determine actor identity
for remote traffic. Kernel peer credentials establish the OS account at
socket creation, not a per-SSH-channel cryptographic identity. A compromised
`dot-admin` UID can act as another live manager using known enrollment
metadata; neither this ABI nor a sudo log promises isolation between processes
sharing that UID. Host root and a compromised kernel/database superuser are
outside isolation. Fencing and credential reconciliation are the response.

## 2. Split the operation before any privilege transition

* `admin principal create/list --remote PROFILE` stays **nonroot** in the
  management dispatcher. Reuse the Principal store routines, stable UUID,
  1,024-byte display label, UUID-exclusive paging (default 1,000/max 4,096),
  and explicit legacy-label omission. Make the shared create routine verify
  that exactly one row with the allocated ID was inserted in the bootstrap
  transaction before success, rejecting a suppressed/rewritten write via
  verified rollback. Hold a fresh shared management guard through the commit;
  release before output. No Principal deletion, role grant or key creation
  follows from creating identity. Unknown creates are reconciled by listing
  exact identities, never retried by label (labels may duplicate).
* `admin principal key add/list/revoke --remote PROFILE` is implemented only
  on an eligible management session. The CLI reads a bounded local public
  key for add using no-follow regular-file handling and sends canonical key
  material, not its pathname or comment. Server independently validates
  the raw Ed25519 key/fingerprint, target UUID and operation-specific fields.
  The server obtains actor UUID, management fingerprint and enrollment UUID
  from its authenticated fixed forced entry, never from public request
  fields or client environment. Neither a Repository role nor matching
  ordinary key alone qualifies the caller.
* Root-local commands without `--remote` retain existing behavior and
  privilege checks, including database-independent local list/revoke.
  The remote helper is a separate wrapper over the same publication
  primitives, not a request to exec those CLI commands or loosen their
  `SSH_ORIGINAL_COMMAND` restrictions. Remote list and revoke require
  successful authoritative actor and target checks; no offline remote
  fallback. If a key incident coincides with DB outage, root uses the
  existing trusted offline path and fences relevant sessions if necessary.

## 3. Proposed launcher and private IPC

### C-D01 — one pinned executable, no command construction

Candidate implementation for supported Linux: a small static
`/opt/dot/libexec/dot-key-helper` (same source/version as the Authority image,
separate link entry and not a client deliverable). It has no Dot CLI router,
dynamic plugins, shell execution, SSH commands, caller-supplied executable or
SQL. The management process uses one fixed noninteractive absolute invocation
of `/usr/bin/sudo` for that executable **with zero helper arguments**, no
shell, fixed working directory and minimal environment. No setuid Dot
binary, capability on the ordinary CLI, shared daemon or client sudo. The
privileged transition is the audited system sudo binary; no general root
authority granted to either SSH account.

A dedicated root-owned sudoers policy must match only the configured
`dot-admin` account, run as root:root, and pin the helper's exact package
digest, absolute path and explicit no-argument qualifier (sudoers `""`).
Proposed required policy: noninteractive passwordless for that command only,
`NOSETENV`, sanitized environment, no PTY or I/O logging that could proxy
the private descriptor, no alternate run-as user/group, cwd/chroot,
preserved extra FDs or broader covering rules, and execute the already
verified file descriptor (`fdexec` semantics). No other `NOPASSWD` rule
for that account or its groups. The exact installed policy and effective
sudo invocation must be checked with the packaged version, including
`visudo` and allow/deny tests; a regex over one drop-in is not proof of
effective policy. Missing capabilities, FD proxying, unsupported sudo,
or digest/policy mismatch keeps C disabled, not a fallback to a shell.
References: [Debian Bookworm sudoers manual](https://manpages.debian.org/bookworm/sudo/sudoers.5.en.html)
and [Linux UNIX socket credentials](https://man7.org/linux/man-pages/man7/unix.7.html).

### C-D02 — immutable typed request and process/FD boundary

Use one private, unnamed Linux `AF_UNIX/SOCK_STREAM` socketpair created by
the dispatcher **as the configured nonroot management UID**. Pass just one
endpoint as fd 0, bidirectional, through the fixed launcher. Stdout/stderr
are independent sinks (never the SSH stream); the typed result comes back
only over that same socket. No filesystem or abstract namespace socket, no
listener, no ability to open a second session. Dispatcher closes its copy
of the child endpoint immediately and marks all unrelated FDs close-on-exec;
no inherited DB connection, keys, spool, credential/membership locks or
SSH network FDs. Helper requires root effective and real UID, no arguments,
the exact connected unnamed Unix stream on fd 0 and
`SO_PEERCRED` UID/GID matching the protected management-account configuration.
Ignore `SUDO_UID`, PID/PPID strings, `SSH_ORIGINAL_COMMAND`, client env and
arbitrary peer-supplied identity assertions for this check. The PID is
diagnostic only. Close all additional inherited descriptors before protected
work and mark fd 0 close-on-exec; ancillary data and passed descriptors are
rejected, with any installed FDs explicitly closed. No inherited TTY,
filesystem/stdin pipe or loopback TCP may substitute. Static entry and
launcher environment must exclude loader, language/runtime, PG service,
search-path and callback variables before any privileged work. Root does
not read an untrusted HOME or cwd.

Read one length-prefixed canonical V1 object (max 4 KiB) into helper-owned
memory with a deadline, and require exact EOF after the client half-closes
its write side. Reject malformed/truncated header, unknown/duplicate fields,
unsupported version/operation, invalid UTF-8, trailing bytes, ancillary
messages and a second request before opening config or accepting mutation.
No compression, negotiation retry, intermediary pipe reinterpretation,
pointer/path reference, or zero-copy user buffer. The immutable fields are:

| Field | Meaning |
|---|---|
| `version`, `operation` | Exact ABI version; `ordinary_key_add`, `ordinary_key_list`, or `ordinary_key_revoke` only |
| `attempt_id` | One dispatcher-generated canonical UUID for local/host audit correlation. Not a public field, authentication factor or retry key |
| `authority_id`, `activation_id` | Current verified serving Authority/Activation, compared to protected configuration |
| `actor_principal_id`, `manager_fingerprint`, `enrollment_id` | Dispatcher-authenticated, canonical and independently verified exact management enrollment; not public client parameters |
| `target_principal_id` | Exactly one existing canonical registered Principal; no wildcard/unfiltered list |
| `public_key` (add only), `fingerprint` (revoke only) | Canonical raw Ed25519 public material or exact OpenSSH SHA256 fingerprint; never options, private material, certificate, comment, pathname or caller-provided forced command |

Helper independently derives add fingerprint from decoded canonical key
bytes; publication renders only the existing fixed ordinary forced mapping
for the target UUID. The attempt ID stays in IPC and trusted audit, never in launcher arguments,
caller control fields or SSH logs. It is not a credential or replay receipt. A response binds operation, target and the exact immutable
request digest, includes only typed bounded data/known status, ends with a
verified length/digest/completion, and is accepted by the dispatcher only
after exact EOF and the helper's expected exit. No raw helper/SQL/launcher
errors, key blob echoes, host path, enrollment UUID, private or DB data are
forwarded to the remote caller. Local capability checks may observe an
ineligible helper but cannot claim C ready on file existence alone.

## 4. Verification, coordination and publication

### C-D03 — recheck on the side that can actually mutate

1. Parse the entire request and validate the peer and C-enabled local
   installation before any protected admission. Load fixed root bootstrap
   config, independent TLS verify-full endpoint and current protected
   Authority/Activation/database witness. Reuse ARM-01B actual PostgreSQL
   identity comparison (cluster ID + database OID/name; exact endpoint) and
   exact login/execution-role graph and attributes. Use only fixed
   parameterized actor/target existence checks in an explicitly read-only
   transaction. No remote SQL, broad monitor role or new table. Configure a
   short database/connect budget; fail closed on missing configuration,
   mismatched witness/roles, missing target, principal or revoked scope.
   Read-only is defense in depth against mistakes in this fixed root
   executable, not isolation if root code is already compromised.
2. The dispatcher releases all guards before launching/awaiting the helper.
   The helper independently uses the same **management membership guard →
   ordinary key-publication guard** order as existing local administration.
   Read-only key list takes shared management eligibility; add/revoke take
   exclusive management eligibility, since either key registry's fingerprint
   collision check must be serialized against enrollment, normal key edits
   and revocation. Reuse the same stable ordinary-key exclusive lock for list capture and
   writes, including serialization of bounded audit append. The list still
   has no exclusive management lock and never publishes a key file. No guard is inherited/passed across privilege transition. Files
   and exact current binding, actor + management fingerprint + **original
   enrollment UUID**, membership, and the registered actor/target are
   verified under the guard immediately before observation/publication.
   Do not substitute a different active key for the same Principal or a
   re-enrollment of the same fingerprint. Re-read under each new admission;
   previous positive status is not authority.
3. Trusted config directory/ancestors and all fixed files use
   descriptor-relative no-follow opens. Validate root ownership, expected
   exact mode/group, regular file, link count 1 and selected inode/metadata;
   reject writable parents, links, special files, replacement and
   unsupported filesystems. No caller-selected pathname, symlink traversal,
   temp directory, restore path, config override or key command. Ordinary
   `/etc/dot/authorized_keys` remains the sole write target; the helper
   never edits any management enrollment or lock inode. Before an add,
   reject fingerprint present in management file or bound to another
   ordinary identity. Exact already-bound key does not change bytes.
   A revoke refuses a fingerprint bound to another ordinary identity;
   absent means desired absence only, not proof of a prior binding.
4. Reuse the existing ordinary key parser, exact fingerprint logic,
   rendering, identity checks, and writer: preserve unrelated bytes,
   stage exclusively in the same root-owned directory, file fsync,
   verify selected inode, atomic rename, directory fsync, verify selected
   published inode again. Do not replace or initialize an absent/corrupt
   authoritative registry from client input. Revalidate both binding and
   ownership before changing the selected file. Exact no-change add/revoke
   must verify selected identity and re-establish file + directory
   durability before success. A write/uncertain reply after rename is
   never proof of rejection. No new transaction log or auto replay.
5. After producing a bounded immutable result, release both guards before
   IPC output. Dispatcher validates sealed result/exit independently and
   uses the **current** management admission before every protected public
   frame/END. Current eligibility/activation and actor matter even for
   terminal errors or a captured list. Network backpressure cannot hold a
   guard, complete a stale response or start a new mutation. If root
   revokes after helper publication but before terminal delivery, pre-admitted
   in-flight bytes may have escaped but the caller cannot assert a new OK.
   Ordinary-key revoke stops eligible new SSH login with that key, not
   already authenticated ordinary sessions; separate Repository revocation
   and operational fencing control ongoing access. A failed/timed-out
   management revocation is not reported effective.

### Bounded resource and audit proposal

| Boundary | Initial upper bound / fail-closed behavior |
|---|---|
| Private ABI | One 4 KiB request, exact EOF within 2 s; one helper child per SSH operation; no retries or detached work |
| Guard and DB | Existing 200 ms monotonic guard budget, including nested local lock acquisition; fixed validation DB connect up to 3 s and read-only statements up to 2 s, no client-controlled SQL/timeouts |
| Total helper | 15 s operation budget, supervised/reaped on cancellation; no data-dependent children. An uninterruptible filesystem/DB wait is not proof of nonacceptance: preserve UNKNOWN, fence if necessary and prove no old helper can publish before recovery |
| Key files/results | Existing 16 MiB per verified key file, candidate key-list max 100,000 rows and 32 MiB verified output; explicit LIMIT, never silent truncation. Only live validated rows for exact target. No result spilling into writable/shared user directories |
| Service | Reuse existing SSH connection/idle/overall limits, no extra port or helper listeners. Package must bound helper memory, open FDs, processes and available disk for same-directory publication; CI exercise saturation and actual cleanup |
| Audit | Trusted host records existing SSH auth and fixed privilege transition, plus helper emits sanitized per-invocation key lifecycle evidence (correlation, UTC, actor/target UUID, ordinary fingerprint if applicable, operation, phase and known/unknown disposition). Use one pre-provisioned root-only bounded append file (candidate `/var/log/dot/arm-key-audit.jsonl`, root-only ancestor, 0600 and 16 MiB cap). No keys/blobs, display labels, DSN, paths, enrollment tokens or raw errors. Open safely and append under existing ordinary guard; record durable admission before changing the key file and terminal disposition after the durability barrier; rotate offline while fenced, no new logging service, index or DB record. If admission audit unavailable, refuse before mutation. If terminal audit fails after possible publication, do not report success or rollback; reconcile actual key state. Audit is never used to authorize, prove receipt, deduplicate or automatically recover. Principal create/list remain nonroot; existing SSH audit plus ordinary authenticated terminal results and consumer audit apply, not a new durable Principal receipt ledger. |

The exact public output remains ARM-01 §5.1 and DD-02: bounded, verified
V1 stream, exact END/EOF and expected SSH exit before success; human/JSON
write failure returns non-success, JSONL without matching complete never
counts as success. Verified collision is CONFLICT, invalid request is
INVALID_INPUT, and verified role/target denial is DENIED_OR_UNAVAILABLE.
A freshly authenticated fact that no accepting action began under bounded
contention may return RETRYABLE; otherwise stopping an uncertain invocation
is UNKNOWN. Helper crash, timeout, sink failure, incomplete/incorrect
terminal, or revoked delivery after possible acceptance is UNKNOWN;
mutation callers reconcile exact state, never blindly retry. After
uncertain ordinary key add/revoke, an exact separately authorized repeat may
restore durability only after state reconciliation and only if current
binding still matches. No deletion of a foreign key by fingerprint inference.

## 5. Packaging and operational gates

* Build the helper and fixed sudoers/policy with the exact reviewed
  Authority source and private version; install only as an explicitly
  opted-in package/image mode, never into ordinary CLI distribution.
  Preflight verifies executables/config and ancestors, digest, version,
  disabled-by-default C opt-in, expected UID/group and effective sudo
  rules. Canonical config is root-owned and cannot be supplied by SSH.
  A valid B-only container/config remains functional with no sudo/helper
  or audit file installed and advertises neither C capability. C's
  `principal_management` and `ordinary_key_management` are independently
  advertised only for fully installed, compatible and enabled operation
  families; do not enable one by implication. Ordinary `dot` permissions,
  port/host key, client profiles, 39 Must, database schema and existing
  business protocol are unchanged. Do not remove container hardening or
  add broad sudo, host mounts, capabilities or access to Docker socket to
  make the helper work. Where the narrow transition cannot work, leave
  the affected C capability disabled. Use one optional protected, nonsecret
  `/etc/dot/arm-01c.json` (root:root 0644) with exact version, current
  Authority/Activation, enable booleans and, only when ordinary key
  management is enabled, the pinned helper digest. No executable or path
  override. Install only after effective policy and package preflight;
  runtime checks the current matching enable record and fixed packaged
  helper identity before announcing the key capability. Actual privilege
  transition still fails closed. Capability reports the presently configured
  ability to attempt, never acceptance of a later write.
* Use the existing B stop/drain/restore procedure for backup restore,
  suspected stale config, DB restore, or succession, with the helper
  explicitly included. Disable C and stop admitting management SSH;
  fence old Authority; stop/drain and verify absence of old dispatcher,
  helper and SQL work. Never activate a restored management file or helper
  allowlist as proof of freshness. Verify current protected operator
  records and independently witnessed DB identity; reconcile ordinary
  authorized keys without silently reinstating revoked keys, preserve any
  needed evidence, and explicitly re-enroll verified management keys
  with fresh enrollment IDs. Confirm the exact installed helper/policy and
  re-enable in order (B then independently opted-in C). If uncertain or
  any potentially publishing process remains, stay disabled. Normal
  same-config process replacement preserves active and retired enrollments;
  it is not permission to treat restored data as current. Existing local
  offline revocation remains the emergency path.

## 6. Verification required before implementation can be accepted

Use real isolated Linux/OpenSSH/TLS PostgreSQL 17, independent client
container and SQL/fs oracles. Compare exact rows, key bytes, file
ownership/permissions and no unauthorized writes. Report measured behavior,
not a substitute synthetic pass count. No cloud/test credentials in the
repository.

| Test | Required oracle |
|---|---|
| C01 packaging/identity | B-only image unchanged and no C capability; opt-in exact sudo path/digest/empty arguments succeeds from real forced management SSH; ordinary UID, different UID/group, direct unprivileged execution and nonroot wrappers never write. Inspect effective sudo rule and exact argv. |
| C02 process boundary | Reject alternate args, executables, run-as, env, shell, PTY, subsystem, forwarding, path/FD and loader manipulation. Test pipes/files/TTY/IPv4 as fd 0, spoofed env versus kernel credentials, SCM_RIGHTS, extra FDs, EOF and EOF-with-parent-holding-other-end, trailing/multiple/oversized requests. Independently prove no credential, descriptor or untrusted bytes escaped. |
| C03 authority binding | Wrong/missing/retired actor, enroll ID, fingerprint, cross-Authority/Activation, wrong TLS DB under same CA, wrong role/membership, DB unavailable, target missing. Both dispatcher and helper deny; no stale authorization; local offline revoke still works. |
| C04 Principal | Real create/list via nonroot without privileged helper execution; UUID paging/completion/legacy-label flags; exact suppressed-row rollback, duplicate label integrity, created Principal zero Repository grants. Drop reply after commit; result unknown, no automatic repeat. |
| C05 key custody | Add canonical ordinary key and authenticate separate real client with only actual Repo rights; management key collision both directions, wrong Principal, private/options/cert/malformed key, exact same key idempotence, correct key rotation. No helper operation affects management membership, identities or grants. |
| C06 durability/faults | Inject before temp fsync/before rename, then after rename/before directory sync, failed/retried file and directory barriers, sink loss, disk/inode exhaustion, symlink/hardlink and selected-inode replacement. Distinguish known no-write and uncertainty by independent bytes; exact repeat reestablishes durability; foreign fingerprint refuses. |
| C07 races/fencing | Live manager revoke and same-fingerprint fresh enrollment, hold request before dispatch, while privilege starts, at guard/DB gate, after rename and during protected frames; no mutation admitted after effective revoke, earlier in-flight action may be UNKNOWN, no lock held over remote output. Measure contention, clean retirement, audit outage and stuck helper fencing. Verify ordinary session semantics and no unrelated grant/row changes. |
| C08 recover/compat | Same-config replacement preserves key state; known stale backup never enables automatically; explicit fence/DB witness/re-enrollment required. No `no-new-privileges` or broad package bypass, no extra ports/DB query interface. Synthetic standalone client only sees intended typed output; B and ordinary Restore/E5 regressions pass. |

**Review decisions requested:** C-D01 exact privilege transition and packaging;
C-D02 process/descriptor trust and narrow immutable ABI; C-D03 authorization,
custody, failure, audit and fencing. Independent security review of this
design is the gate to implementing C. The package policy, helper and
fault tests themselves require separate real evidence before enabling the
feature; no approval of those future artifacts is implied here.
