# Authority-host Principal administration

The existing Repository Admin / Operator are scoped business access roles, not host administration. A Principal is a stable registered UUID and display label, not a password, role or Repository. Creation grants no Repo access. The operator creates the first Repo and its Admin using the existing local bootstrap command.

Trusted authority-host local root, not a remote SSH command, may use:
```sh
sudo dot admin principal create --name "Sales agent" --format json
sudo dot admin principal list --format json
sudo dot admin principal key add --principal P --key-file /secure/path/agent.pub
sudo dot admin principal key list --principal P
sudo dot admin principal key revoke --principal P --fingerprint SHA256:...
sudo dot admin repository create --name customers --owner P
```
Create/list and key-add registration check use existing root-owned bootstrap config, TLS verify-full, only dot_bootstrap role (no schema expansion, runtime cannot INSERT principal). Generated UUID immutable; duplicate labels allowed; no automatic role, deletion or ID reuse. Incomplete creation must be reconciled by list; don't blindly reissue. Principal remains after key removal so historical requests/transactions retain identity.

Dedicated, pre-provisioned root-owned /etc/dot/authorized_keys mode 0644 is the only target. SSH daemon must already use this file with restricted account, NoTTY/no forwarding and existing fixed command. Only canonical raw Ed25519 public key is supported; private keys, options/certificates, malformed/multiple keys rejected. CLI installs fixed restrict forced-command mapping with server-bound Principal; no arbitrary key options. Fingerprint is OpenSSH SHA256 of key wire blob. Existing supported lines and comments preserved byte-for-byte, unknown/ambiguous entries fail closed. Same key/same principal repeated add is idempotent; same active key/different principal denied. A new key may rotate alongside old one; use distinct key material per identity. Revoke exact principal/fingerprint; does not delete identity or alter Repo grants.

Root-only stable lock, same-directory exclusive temporary file, validated existing inode, fsync file, atomic rename and fsync directory. Concurrent manual edits outside management lock are forbidden; no SSH daemon config changes. Key listing/revocation remain local during DB outage. Removing key prevents new authenticating sessions using it, not termination of already authenticated sessions; revoke corresponding Repository roles and/or fence sessions for immediate authority denial. Never assume revocation erases downloaded files.

Validation: parser negatives, duplicate/cross-principal, exact revoke, preservation, real disposable PostgreSQL bootstrap vs runtime INSERT denial; actual OpenSSH two key rotation and one-principal identity, no initial Repo grant, grant enables reads, revoke one key prevents new sessions while other remains valid, separate Repo revocation stops it. No actual operator identities or production SSH config affected. DotHub remains future UI/API adapter.
