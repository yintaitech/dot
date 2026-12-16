# Dot Linux release artifacts (engineering preview)

One source, one Linux amd64 Go binary, two distribution forms. Authority runs a restricted OpenSSH server and connects to **an independently provisioned PostgreSQL** with TLS verify-full. Client runs the downloaded CLI with local OpenSSH and a supported Linux/ext4 workspace. No HTTP daemon, Docker-in-Docker, database bundled in image, auto migrations or cloud-provider dependency.

## Publication

- PRs: regular Foundation followed by build, image binary checksum equality and real isolated PG17/TLS/SSH smoke. CI artifacts are downloadable on the Actions run page; no registry/release write token.
- Main push: only after Foundation and image smoke, push `ghcr.io/yintaitech/dot:main-<40-character-commit>` and rolling `main` if still the current main head. The binary remains a build artifact. Main is engineering preview, not stable release.
- Owner-created stable semantic version tag such as `v1.0.0`: tag commit must be reachable from main; CI re-runs Foundation/build/smoke, pushes `ghcr.io/yintaitech/dot:v1.0.0`, then publishes GitHub Release binary and checksum plus license/provenance. No automatically created tag, no automatic long acceptance dispatch. G-DOT and owner release decision precede creation of a stable tag. GHCR and GitHub Release are distinct publication steps, not distributed atomicity; actual failed step is reported and safely reconciled. Do not replace an existing release or silently move a version tag.
- A newly created GHCR package may need official repository owner visibility/access configuration; do not claim anonymous pulls before checking. These workflows do not automatically redeploy any hosts.

Linux CLI install after an approved tag exists:

```sh
curl -fLO https://github.com/yintaitech/dot/releases/latest/download/dot-linux-amd64
curl -fLO https://github.com/yintaitech/dot/releases/latest/download/dot-linux-amd64.sha256
sha256sum -c dot-linux-amd64.sha256
chmod +x dot-linux-amd64
./dot-linux-amd64 --version
```

Install to a chosen path; avoid silently replacing Graphviz `dot`. Install OpenSSH client on host and configure existing `/etc/dot/client.json` and trusted profiles for the SSH endpoint/host-key and named Principal. macOS not supported.

## Authority container (operator-managed)

The image has an unprivileged SSH session account `dot` UID/GID 10001; root sshd master is required to switch session identity. It exposes TCP 2222; use a host-specific network/firewall, SSH key auth only. No privileged container, no docker socket. The image is server-only by purpose, but the exact CLI binary also supports trusted local operator commands via `docker exec`. Persist a **whole directory** for configuration so authorized key changes can use existing atomic rename/fsync logic. Never copy real secrets into the Git repository, image, build context, command-line arguments or public CI. Use root-owned host path, mode 0755; files:

| File | Ownership / mode | Purpose |
|---|---|---|
| authority.json | root:10001 0640 | Existing exact Authority/activation/host fingerprint/runtime UID=10001/verify-full DB URL, enable flag |
| authorized_keys | root:root 0644 | Start empty or existing exact restricted per-Principal keys created by Dot admin |
| rds-ca.pem | root:root 0644 | Existing vendor-neutral CA content; filename retained for CLI compatibility |
| ssh_host_ed25519_key | root:root 0600 | Persisted stable host private key, never baked into image |
| bootstrap.json | root:root 0600, only when needed | Existing dedicated bootstrap DB role URL for local admin; remove when no longer needed |
| offline-verify.json / succession records | match existing DD-04 configuration | Optional operator-controlled maintenance evidence, never auto-generated |

Use an explicitly generated/persisted Ed25519 host key and existing trusted authority IDs; a new container is not an Authority succession. Configure DB roles/migrations using existing operator-controlled procedure, not runtime `dot_runtime` login. Existing DD-04 fencing, backup/restore/rotation policy applies unchanged. Startup validates host fingerprint and existing authorized-key encoding, requires exact root ownership and restrictive modes; missing config fails closed. Existing serve path checks complete credentials/UID/TLS and request binding. No startup mutation of DB or identity.

Example after correct trusted configuration and a published preview image (replace config directory with approved actual instance path):

```sh
docker run -d --init --name dot-authority --restart unless-stopped \
  -p 2222:2222 \
  -v /srv/dot/authority:/etc/dot \
  ghcr.io/yintaitech/dot:main
```

For reproducible operation use exact image digest or stable immutable version, not floating main. Host port visibility and the external DB network/credentials remain operator decisions. This is an engineering candidate, not production deployment certification. Smoke fixture starts a separate disposable PG17 on an internal Docker network, uses ephemeral synthetic TLS/SSH keys, executes clone/add/commit/update and independent SQL checks, with no exposed host ports. It does not qualify a real cloud instance or provide host disaster recovery certification.
## Immutable tagged publication and recovery

Formal tags are owner-controlled and exact `vX.Y.Z` only. The tag must be reachable from main during build; the publisher re-reads the remote ref and annotated-tag peeled commit before every mutation/finalization. It does not create or move a tag. Main preview and a manual long check have independent groups. Foundation and artifact build groups may cancel superseded PR/main builds; publication jobs have independent serial non-cancelling groups. A manual dispatch cannot cancel a running main publication. Main rechecks current remote HEAD immediately before advancing the rolling alias. GitHub may replace a *queued* concurrency contender; a cancelled/not-started official publisher must be rerun on its actual tested artifact.

Official formal publisher uses one serialized job for image and Release. Preflight authenticates GHCR and enumerates all releases including drafts. Only verified `MANIFEST_UNKNOWN` means the formal registry tag is missing; auth/network/ambiguous failure stops. If already present, the exact manifest digest and image config ID must match the tested candidate; the image by digest is pulled and the embedded binary SHA independently checked. Never push an existing formal tag. If the release exists without the exact image, stop rather than reconstruct or silently move it.

The formal `source.txt` has four fields:
```
version=v1.0.0
commit=<40 hexadecimal Git SHA>
cli_sha256=<64 hexadecimal SHA-256>
authority_image_digest=sha256:<64 hexadecimal registry manifest digest>
```

The same exact record binds the draft release body. Create a draft only after confirmed tagged image; before upload verify its existing assets' GitHub API SHA-256 and sizes against the original validated artifact. Only upload omissions; no clobber/deletion, and no adopting an unrelated draft or partial/starter asset. Publish the draft after full equality and a final tag/registry recheck. An already published matching release is a no-op, not an overwrite. If image push succeeded but release failed, rerun **only the failed publication job** in the original run to consume the original successful build artifacts. If a full rerun rebuilds different bytes or original artifacts expire, safely fail closed; never regenerate and replace an existing version. A manual recovery may be needed if registry or draft/asset state is ambiguous. GitHub API asset SHA-256 is used to reconcile stored bytes ([API contract](https://docs.github.com/en/rest/releases/assets)). This is not a cross-service atomic transaction or a guarantee against operators independently changing GHCR tags; restrict formal tag/package mutation to the reviewed workflow and trusted release operators. Enable GitHub tag rules and immutable releases where available as owner-controlled safeguards, not an implied setting change in this PR. Main preview labels are rolling engineering builds; use the published manifest digest rather than a preview tag for exact deployments.

## Operations and replacement

Use Docker resource constraints (choose CPU/memory and review actual workload; example `--cpus=2 --memory=4g` is not a certified sizing result) and configured log rotation, e.g. `--log-driver=json-file --log-opt max-size=10m --log-opt max-file=3`. The existing DD-05 initial support envelope is at most 8 active Authority serve processes per host, 512 MiB spool per command. The image's SSH MaxSessions limits channels per connection, **not global SSH sessions**. The operator must impose the host/container session admission limit and monitor concurrent active serve processes; this PR does not add a scheduler or claim enforced global eight-session admission. Bound/monitor the spool filesystem, allow capacity for at most eight × 512 MiB plus filesystem/temporary overhead, reserve free bytes/inodes and handle exhaustion as explicit incomplete/resource failure; do not clear unknown outcomes or persist authority history there. Optional dedicated disk/directory bind to `/var/lib/dot/spool` must be owned UID 10001, mode 0700, with underlying trusted parent and sufficient space. Log rotation may retain sensitive infrastructure metadata; no credentials in logs.

Distinguish container/SSH liveness (Docker running state, SSH listener and configuration `sshd -t`) from actual database service readiness (authenticated, authorized read-only Dot CLI against the expected Repo and Authority, including TLS verify-full). A listening socket is not proof PG is healthy; no automatic write probes or public HTTP health daemon. Upgrade by selecting reviewed digest, draining/fencing old service as required and replacing the container while keeping exact mount contents, host key, authority/activation, PG database and grants. Never run competing service for the same authority without the documented operational safeguards. No automatic host deployment or configuration changes.

The original candidate PR run [49727126538](https://github.com/yintaitech/dot/actions/runs/49727126538) passed Foundation and actual image PG/SSH smoke, including real accepted Commit. It did not execute publication (both jobs skipped), repeat official tags, or the newly added security/config/recreate assertions. This review revision adds offline guard negative tests and actual container startup failure/recreation tests; their result remains pending actual new CI. No formal tag or release created.

Second independent review R06/R07 (2026-12-16): `test -z "$(audit_assets)"` could hide a nonzero audit exit, and a failed remote main query could be mistaken for a valid newer HEAD. The candidate now explicitly checks the status of every release enumeration, asset audit, manifest probe and tag/ref lookup, then checks the successful output. A complete or partially emitted API page followed by error is not valid evidence. The main rolling alias is skipped only on a successfully decoded different 40-hex HEAD; transport/malformed/empty query failure fails the job. The actual Bash publisher is exercised offline with stub external CLIs and a mutation trace: final API error, partial pagination error, mismatched digest, incomplete draft and release lookup error cannot execute draft publication; exact complete assets permit it; post-publication audit failure reports failure rather than pretending success; three distinct main-head decisions plus malformed query are covered. Local six unittest methods (including nine+ subcases) passed; actual next CI pending. No actual tag or GHCR write was used by fault tests.

### Optional ARM-01B management lane

Default: disabled. Absence of the root-owned `/etc/dot/database-binding.json`
keeps the SSH listener on its ordinary configuration and preserves existing
bootstrap/runtime behavior. The supported image includes a non-login-purpose
`dot-admin` account (UID/GID 10002) serving the same listener and host key when
explicitly enabled, with a separate authorized-key file; no public port,
sidecar, shell, migration, helper, or runtime role grant is added.

Provision off-line, with the Authority stopped. Create distinct, nonowner
NOINHERIT PostgreSQL LOGINs for runtime, remote management and local bootstrap.
Runtime can SET ROLE dot_runtime but not dot_bootstrap; each bootstrap login
can SET ROLE dot_bootstrap but not dot_runtime. These roles must have exactly
the single approved PostgreSQL 17 membership with `ADMIN FALSE`, `INHERIT FALSE`,
and `SET TRUE`, and neither execution role may itself belong to any role.
Both login and execution roles must be non-superuser, nonowner, NOINHERIT and
lack CREATE ROLE, CREATE DATABASE, BYPASSRLS and replication attributes. The
database operator grants
only this extra built-in function privilege to the two execution roles:

```sql
GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO dot_runtime, dot_bootstrap;
```

No monitoring/superuser role is required. From each actual separately
authenticated TLS verify-full connection, the trusted operator verifies role,
canonical host/port/database configuration and the observed database identity
tuple, using a read-only witness (not a URL parameter supplied by a client):

```sql
SELECT c.system_identifier::text, d.datname, d.oid::text
FROM pg_catalog.pg_control_system() c
JOIN pg_catalog.pg_database d ON d.datname=pg_catalog.current_database();
```

Only if the two actual lanes and local bootstrap match, install these files
in the existing root-owned Authority config mount:

| Name | Owner:Group / mode | Contract |
| --- | --- | --- |
| `authority.json` | root:10001 / 0640 | Existing runtime config and runtime-only DSN. |
| `management.json` | root:10002 / 0640 | Exact string fields `version` (= `1`), `authority_id`, `activation_id`, `uid` (= `10002`), `database_url` (management-only verify-full DSN, same canonical TLS endpoint). |
| `bootstrap.json` | root:root / 0600 | Existing local operator config with distinct bootstrap-only login. |
| `management_authorized_keys` | root:root / 0644 | Initial empty regular file; populate exclusively via local management commands. |
| `management_authorized_keys.lock` | root:root / 0644 | Initial empty regular file; do not replace its inode while a daemon is running. |
| `database-binding.json` | root:root / 0644 | Install last. Exact string fields `version` (= `1`), `authority_id`, `activation_id`, `host`, `port`, `database`, `system_identifier`, `database_oid`. No credentials. |

Use an explicit dedicated Ed25519 management key for each existing Principal.
An ordinary key never confers management qualification. The TLS endpoint and
database witness are checked independently within each real PG connection, not
inferred from a shared CA. Root may enroll a key before enabling the lane.
No principal or ordinary-key management is exposed remotely in this phase.

```sh
sudo dot admin authority grant --principal PRINCIPAL_UUID --key-file /secure/admin.pub
sudo dot admin authority list --format json
sudo dot admin authority revoke --principal PRINCIPAL_UUID
dot remote status --remote production-admin --format json
dot admin namespace list --remote production-admin --format jsonl
dot admin namespace create --remote production-admin --name example --format json
dot admin repository create --remote production-admin --name example/customers --admin PRINCIPAL_UUID --format json
dot admin repository list --remote production-admin --namespace example --format jsonl
dot repository catalog --remote production --name example/customers --format jsonl
```

One same-Authority profile per lane; both pin the same serving identity,
independently verify Principal and capabilities, and never fall back to another
account or database. Management lists return the authenticated manager's own
effective Repository role, not authorization for another profile. Only existing
ordinary grants authorize the ordinary catalogue. A valid empty list is not a
denied or interrupted query. Inventory is limited to 100,000 rows and 128 MiB
per verified response in B (32 MiB for JSON aggregation); use JSONL where
JSON aggregation alone exceeds its cap. Failed output, lost terminal replies and uncertain
mutation transport return non-success; reconcile authoritative inventory before
authorizing a new invocation. Never replay a create automatically.

Both local key writers take the management guard before any ordinary-key lock.
Management admission checks the exact key and enrollment UUID under its local
guard immediately before database work and each protected frame. No guard is
held during a network client read/write. Admission waits at most 200 ms for the
local guard. After a pre-mutation admission refusal, a verified RETRYABLE
response is possible only if the same credential can freshly authenticate within
the diagnostic budget; that path never retries the mutation. Revoked or
interrupted response delivery cannot certify a refusal. A bounded rejected revoke is not
effective: retry after active work or fence the lane. Locally revoking the last
manager needs no database and preserves ordinary access. OS root and an already
compromised management UID are outside untrusted client isolation.

Regular replacement with intact config and the same continuously operated
Authority preserves enrollments. For backup restore, stale config, restored DB,
or Authority succession: **keep ARM disabled**, fence the prior Authority and
stop/drain the old management SSH and SQL sessions. Never mount a restored
witness as active. Independently reconcile keys and prior revocations against
current protected operator records; empty the stale membership only within the
fenced restore procedure and explicitly enroll current approved keys, obtaining
fresh enrollment IDs. Re-witness all connections and enable only after proving
no old live sessions remain. Copied cluster identity is not proof of database
freshness. No automatic restore or same-fingerprint resurrection.

### Optional nonroot Principal management (ARM-01C1)

C1 implements only Principal creation and UUID cursor paging on the existing
pinned management profile. It does not add a helper, sudo, remote key
management, or any PostgreSQL roles, grants or tables beyond the ARM-01B
provisioning already required. Principal creation itself grants no
Repository access. The CLI verifies the current management status
advertises `principal_management` before dispatch; a verified absent
capability is `UNSUPPORTED`, never a fallback to local commands. Unknown
creation requires reconciliation through authorized paging, not retry or
inference by label.

To opt in, stop the Authority and verify all old sessions and work are
gone, provision a root:root 0644 `/etc/dot/arm-01c.json`, and restart. Use
the actual configured Authority/Activation UUIDs:

```json
{"version":"1","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_management":true,"ordinary_key_management":false}
```

Keep the file absent for B-only deployments. Install a compatible C1
management CLI before enabling Principal, because an old B CLI intentionally
validates only the B management status array. The ordinary status and
existing repository commands remain unchanged. Neither C1 nor a key-mode
boolean can enable the unimplemented key helper. Do not hot-toggle the gate:
stop, verify drain, update or remove the opt-in file, restart, then check
the actual remote status using the pinned management profile.

```sh
dot admin principal create --remote production-admin --name "Sales agent" --format json
dot admin principal list --remote production-admin --limit 1000 --format jsonl
```

Use the returned `next_after` for an explicit subsequent page. Empty pages
and omitted legacy display labels are typed, complete results rather than
failures. The local host-only Principal and SSH key commands remain
available with their existing authorization.

Historically empty display labels are returned unchanged on reads; creation
continues to reject them. The maximum-page escaping and real performance
evidence is tracked in [DD-02's ARM-D gate](../../docs/dd/DD-02-cli-and-ssh.md#arm-01c1-implementation-slice);
small C1 regression pages are not scale or latency measurements.

### Optional ARM-01C ordinary-key helper image

The default Authority image does not contain sudo or a privileged Dot helper.
C3 uses the separate, explicitly selected `Dockerfile.keys` variant. Build
`./cmd/dot-key-helper` as a static Linux binary from the exact selected Dot
source; place the binary named `dot-key-helper` and the checked-in
`packaging/authority/key-entrypoint.sh` in that build context.
Use the exact existing Authority image as `AUTHORITY_IMAGE`. The derivative
adds Bookworm sudo with one pinned, no-argument, no-PTY/no-I/O-proxy rule.
Do not layer other sudo grants, mount configuration over that policy, or run
the Authority container privileged. The standard publisher does not publish
this optional variant. No new listener or login account is added.

With management stopped and all old SSH/dispatcher/sudo/helper/DB sessions
drained, provision a persistent private root-owned `/var/log/dot` directory
bind on the supported Linux ext4 host filesystem (0700), with an initially empty `arm-key-audit.jsonl` (root:root 0600).
The log must live inside that bind, not on a separate file mount. Keep the
existing root-owned key files and both locks in `/etc/dot`.
Independently configure the protected bootstrap and exact ARM DB witness,
then opt in with `ordinary_key_management: true` and the SHA256 of the
packaged helper in `/etc/dot/arm-01c.json`. The Principal flag is separate.
The root startup preflight attests the selected persistent mount for the
nonroot dispatcher; a missing/incorrect bind does not advertise ordinary-key
management. The active capability allows a new attempt, not a promise of
successful audit admission or a reservation. A full log, unresolved tail,
failed storage I/O or busy lock can still refuse the individual operation. Check CLI/Authority compatibility first;
do not publish or enable the variant by copying it into the standard image.

If the log is full, damaged or contains an incomplete/uncertain pair, or
if the empty `.arm-key-audit-inflight` custody fence remains, keep the
service stopped and prove the old helper cannot publish. Preserve the
exact log and fence together, reconcile the actual key file and current
enrollment independently, and record the outcome. Install and sync the new
empty log and directory before re-enable. Never silently clear a fence or
truncate rejected evidence. The fence has no operation data and is removed
only after a durable terminal; it avoids assuming an apparently complete
append persisted after an fsync failure. Host-local emergency key revoke
does not use the audit log or helper. See ARM-01C §5 for restore fencing.
