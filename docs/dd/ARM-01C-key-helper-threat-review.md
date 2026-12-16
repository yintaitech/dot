# ARM-01C · Principal and ordinary SSH key administration

**V0.2 proposed threat design, for independent security re-review.**
Addresses the R01–R04 review of `e53abde`. Baseline:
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

1. Parse the entire request and validate the peer and current independently enabled ordinary-key feature (§5.1) and its local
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
   and revocation. Reuse the same stable ordinary-key exclusive lock for
   list capture and writes, including serialization of bounded audit append.
   The list takes no exclusive management lock and never publishes a key
   file. No guard is inherited/passed across privilege transition. Files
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
   ordinary identity. Exact already-bound key does not change bytes. The shared ordinary key editor checks the 100 active keys per Principal before admitting a new distinct key; it never truncates or auto-revokes historic over-cap bindings. A new distinct key is allowed only when the count is below 100; there is no new global or management-key limit.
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
| Audit | Persistent trusted root-only bind and explicit bounded capacity reservation/tail recovery as below; no runtime fallback to container scratch. |

### C-D04 — durable helper audit, not a business receipt

For the ordinary-key helper, require a pre-provisioned, **persistent** trusted
`/var/log/dot` directory bind in the supported container deployment, with
root-owned ancestors, a root-only directory and a root-owned regular
`arm-key-audit.jsonl` (0600, link count 1, 16 MiB cap). No ephemeral
container layer, writable client mount, stdout substitute or new logging
service. Open the fixed file no-follow, verify mount/file identity and
validate the bounded log under the ordinary guard. Record only local
correlation, UTC, actor/target UUID, ordinary fingerprint where applicable,
operation and disposition; no key bytes, labels, DSN, secrets, enrollment
UUIDs, paths or raw errors. SSH and sudo separately provide the existing
host authentication/transition evidence. Principal create/list remains
nonroot and uses existing SSH/consumer audit, not this key-custody log.

Use a canonical adjacent admission/terminal pair, each at most 1 KiB
including its newline, for a helper invocation that reaches audit
admission. Before any key mutation, while holding the ordinary guard,
validate complete matching prior pairs, reserve the **full pair** against
both the logical cap and backing storage (supported Linux KEEP_SIZE extent
preallocation beyond EOF, without observable padding), and durably append
admission. A free-space check, a successful first append, or a terminal
reservation made after writing the key file is not enough. If unsupported,
at cap, out of storage/quota, corrupt, fenced, or unable to confirm durable
admission, refuse before the key path can publish. No lock during result
delivery. An extent reservation is not a durability promise: append and
sync terminal after the actual key durability barrier; if it fails after
the key might have published, return UNKNOWN and stop further remote helper
admission rather than reporting accepted or rolled back.

A partial line, malformed/mismatched pair or full admission missing a
terminal is an **unresolved tail**. A single empty root-only custody fence
in the same persistent bind is durably selected before admitting key
publication and cleared only after a durable, known terminal. It is
necessary because an apparently complete append can be readable even when
its final fsync failed. It stores no identifiers, receipts, or replay data
and follows the same offline archive/reconcile/re-enable procedure as a tail.
For either condition, never silently truncate, fill it with a
guessed outcome, or accept new key operations. Root fences/drains the
helper (§5.1), preserves and archives the exact previous file, independently
reconciles the selected ordinary key file and current authorization, records
the finding in operator records, and installs an empty, correctly owned
replacement in the durable bind with file/directory sync before re-enable.
Rotate healthy full logs under the same fence; no online repair or implicit
GC. Normal container replacement must retain the same persistent audit
state; a fresh empty container file cannot erase a blocking tail. Trusted
host-local emergency revoke does not depend on this log or the remote helper;
use it even if the log is full, damaged or the database is down. Audit is
neither a second business audit nor authority, receipt, replay ledger or
source of truth for key state.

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

### 5.1 Two explicit feature gates; changes are offline only

Use one optional protected, nonsecret `/etc/dot/arm-01c.json` (root:root
0644, no-follow, bounded canonical exact schema). It binds current
Authority/Activation and has independent default-false
`principal_management` and `ordinary_key_management` booleans; require
a pinned helper digest only for ordinary-key management. No alternate
binary/path/DSN, feature database, network toggle, reload endpoint, cache
that can skip validation, or new management service. Absent file leaves
B-only behavior. Malformed or inconsistent config disables **C**, not the
existing B operations. Both true flags require the current valid B witness
and enrollment; one flag never implies the other.

* **Principal gate:** dispatcher checks the current flag and matching
  serving Authority/Activation plus existing B actor, DB and role checks
  before every operation and protected frame/END. No helper invocation.
* **Ordinary-key gate:** dispatcher applies the same exact current flag,
  binding and B eligibility check before launch and before protected
  frames/END. It requires the matching fixed installed helper and audited
  packaging preflight. The helper itself independently reopens and verifies
  this gate/digest, protected bootstrap/Authority binding and current exact
  enrollment under its canonical guard before any protected read or
  possible write. A previous status, parsed request, successful sudo, or
  connection established under an old flag never suffices. Invalid helper
  policy, missing durable audit bind or unsupported narrow root transition
  disables key capability, not independent Principal or B operation.
  The optional image verifies the durable bind at startup and publishes only
  a root-owned volatile directory device/inode/mount-ID attestation. The
  dispatcher checks that the same directory is selected, without gaining
  access to the private log. This is installation/configuration eligibility,
  not permission to read the log or a guarantee of capacity/lock availability:
  dynamic absence, a full/invalid log, or an unresolved tail still refuses
  an individual operation at the privileged boundary.
  Status reports currently validated eligibility to attempt, not a future
  success or a reservation.

**Activation, flag/digest/policy changes and deactivation are stop → verify
drain/terminate → install → restart only.** Stop the affected Authority
service/listener first, then verify no old management SSH, dispatcher,
sudo monitor/helper or associated DB sessions remain before changing
configuration, package or audit mount. No hot reload; removing the file
alone is not an operational fence. If a helper is stuck, first fence new
management ingress, using trusted host controls to stop or drain old
processes, and prove none can still publish before replacement or
reactivation; don't assume a nonroot dispatcher can signal a root helper.
Close the private endpoint on timeout; supervise/reap the child and use
proved package-specific cancellation from C2 and the packaged C3 helper.
  These tests bound normal socket cancellation, not arbitrary blocking
  filesystem/DB kernel calls. The dispatcher still waits to reap sudo; a
  timeout is never a proof that a stuck child cannot write. An in-flight mutation whose
nonpublication is not established remains UNKNOWN through stop/restart;
reconcile its actual durable key state before any new attempt. Preserve
the unresolved audit evidence. Neither elapsed time nor clean process exit
alone proves rollback. Revalidate both database lanes, config, package,
policy and audit before restart.

For backup restore, uncertain freshness, restored DB or Authority succession
use that same fence with C disabled, existing ARM-01B operator reconciliation
and explicit fresh enrollment UUIDs; independently verify the current DB
and Authority/Activation, do not reinstate a restored ordinary/management
key by default and never treat a restored config or audit log as current
authority. Only then re-enable B and independently chosen C features.
Intact same-config process replacement preserves the gates, enrollments,
revocations and audit state; it is not the stale-backup path. Emergency
root-local offline revoke remains independent of C.

### 5.2 Explicit B/C CLI compatibility (no negotiation or fallback)

Keep the existing V1 operation/checksum/EOF contract. For C-capable CLI
validation, the ordinary status capability array stays exactly B; the
management status array must be one of exactly four supported sorted sets:
unchanged B; B + `principal_management`; B + `ordinary_key_management`;
B + both. Other/malformed/duplicate/out-of-order capabilities are not
compatible status. Validate host pin, Authority/Activation, Principal and
lane first. Gate each C invocation on its own **observed** capability; an
absent capability on a valid B/partial-C status is known unsupported for
that operation, without sending a mutation. Do not retry a blocked C
request as a B call, switch profile, call local root, or reinterpret a
truncated status as an old peer.

| Client × Authority | Required behavior |
|---|---|
| B × B | Existing exact management and ordinary status/operations unchanged; no C advertised. |
| C × B | Same exact B set accepted; authorized B actions remain usable; both C features unavailable, no C operation sent. |
| B × C | Ordinary status and B operation wire stay unchanged. B management status accepts C-disabled (B set); it may reject status with either C flag active because its validator intentionally requires the exact B array. No claim of healthy/compatible management status in that case. Upgrade management clients before enabling either C flag. |
| C × C | C-disabled, principal-only, key-only and both enabled must be verified; only present feature may be attempted; ordinary B lane/Repository roles unchanged. |

This chooses a matched management client/Authority upgrade where required,
rather than adding alternate status RPCs, announcement-version negotiation
or generic unknown capability acceptance. Existing pinned V1 B clients and
their parser remain unchanged. An older client that deliberately sends a
B operation without using status does not acquire C authority; its B action
is still subject to actual B authorization. Verify all four client/server
combinations with real separately built B and C CLI binaries and actual
SSH, including a partial-C negative for each flag and no automatic fallback.
DotWorks upgrades/pins its compatible CLI before enabling C controls or
turning either server flag on; capability is never business authorization.

### 5.3 First technical proof of the privileged boundary

I/O and privilege behavior must be proven on **actual Docker Debian
Bookworm sudo/OpenSSH packaging**, not a host shell mock, a substitute
nonroot binary or ordinary pipes. Use the opt-in package only in a disposable
isolated fixture and a deliberately **inert** helper with no linked key
writer or DB credentials. No real key registry is mounted; use disposable
SSH admission keys and independently monitored sentinel paths. Prove the exact
digest-pinned executable and zero arguments, expected fixed cwd, absence
of arbitrary cwd/exec/environment/run-as/extra-FD permitted routes, actual
socketpair FD 0 in both directions without PTY/I/O proxy substitution,
kernel-reported expected pre-transition peer UID/GID, and child/sudo
monitor termination/reaping on cancellation or timeout. Verify no
`--privileged` mode, Docker socket or broad privilege environment, and
negative runs for wrong digest, path, args, UID, socket type, stale
evidence and extra/ancillary FDs. Demonstrate unchanged sentinel registries
and no DB mutations independently. Only a separate reviewed proof can
admit a future real key writer to test.

## 6. Implementation and acceptance gates (not approved)

| Gate | Work and exit |
|---|---|
| C1 — nonroot Principal | Implement and validate Principal create/page alone under the explicit gate: no helper or sudo policy, exact insert/rollback, paging and machine compatibility. |
| C2 — inert helper boundary | First privileged code is only the isolated inert Bookworm proof (§5.3); inspect the actual package/effective policy, prove socket/peer/cancel behavior. No real key reads/writes, no ordinary-key capability in this stage. Require an independent approval of proof before C3. |
| C3 — key operations | Only then implement and validate real guarded key operations, audit durability, SSH semantics and failure/restore/compatibility regressions. Remain default disabled and stop for independent implementation review. |
| D — integrated acceptance | Complete remaining ARM-01 end-to-end/performance and consumer evidence, separately gated; C design alone does not authorize D or E5.4. |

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
| C08 recover/compat | Same-config replacement preserves key/audit state; exact B/C matrix and partial flags (§5.2) on real separate binaries, no silent fallback; stale backup never enables automatically; explicit fence/DB witness/re-enrollment required. No broad package bypass, no extra ports/DB query interface. B/Restore/E5 regressions pass. |
| C09 flags/retirement | Independent disable/enable, stale status/session/helper attempts across stopped upgrade, non-terminating helper and unresolved publication. Prove old processes absent before config replacement; forced stop never invents a terminal outcome. |
| C10 audit capacity/recovery | Backing storage and logical cap reservation covers two full records before mutation; fail before write on quota/ENOSPC/reservation/record validation, exercise failed terminal after durable key change, incomplete tail survives restart and blocks next helper. Offline repair/archive, no synthetic success, local root emergency revoke still works. |

**Re-review decisions requested:** C-D01 exact privilege transition and
packaging; C-D02 process/descriptor trust and narrow immutable ABI; C-D03
authorization, custody, failure/fencing and compatibility; C-D04 durable
audit capacity and offline recovery. R01 → §5.1/C09; R02 → §5.2/C08;
R03 → C-D04/C10; R04 → §5.3/C1–C3. Independent security review of this
design is the gate to implementing C. The package policy, helper and
fault tests themselves require separate real evidence before enabling the
feature; no approval of those future artifacts is implied here.


### ARM-D measurement obligations for the key lane

Without cache or weaker security checks, record the SHA-256 package check count
and sudo child count for one complete status/read/mutation exchange, including
capability preflight and every protected frame/END. Record management guard
hold time p50 and p95 separately from queue wait and network delivery. Measure
key-list wall-time and RSS across empty, representative, and upper-bound
ordinary registries, including multi-frame lists, and record guarded audit
scan/reservation time with healthy paired logs near the 16 MiB cap. Separate
successful steady state, audit-cap refusal, and concurrent operations; report
actual sample count and unique run/environment, not an extrapolation. This is
an ARM-D evidence requirement and does not change the C3 validation paths.
