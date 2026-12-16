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
