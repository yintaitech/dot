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
