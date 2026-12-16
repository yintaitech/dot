# Authority-host Principal administration

The existing Repository Admin / Operator are scoped business access roles, not host administration. A Principal is a stable registered UUID and display label, not a password, role or Repository. Creation grants no Repo access. The operator creates the first Repo and its Admin using the existing local bootstrap command.

Trusted authority-host local root, not a remote SSH command, may use:
```sh
sudo dot admin principal create --name "Sales agent" --format json
sudo dot admin principal list --limit 1000 --format json
# Next page: --after NEXT_AFTER_UUID
sudo dot admin principal key add --principal P --key-file /secure/path/agent.pub
sudo dot admin principal key list --principal P
sudo dot admin principal key revoke --principal P --fingerprint SHA256:...
sudo dot admin repository create --name yintaitech/customers --admin P
```
Create/list and key-add registration check use existing root-owned bootstrap config, TLS verify-full, only dot_bootstrap role (no schema expansion, runtime cannot INSERT principal). Generated UUID immutable; duplicate labels allowed; no automatic role, deletion or ID reuse. Incomplete creation must be reconciled by paginated list; don't blindly reissue. List uses exclusive UUID cursor (default 1,000, max 4,096 rows); JSON data includes principals and next_after (empty at end). New-label limit 1,024 bytes and worst-case escape expansion keep each page below 32 MiB. Legacy labels exceeding 1,024 bytes have explicit display_label_omitted and display_label_bytes, retaining UUID without an unbounded response. This is not a multi-page transactional snapshot; quiesce creation or repeat from the beginning when reconciling an uncertain create amid concurrent registration. Principal remains after key removal so historical requests/transactions retain identity.

Dedicated, pre-provisioned root-owned /etc/dot/authorized_keys mode 0644 is the only target. SSH daemon must already use this file with restricted account, NoTTY/no forwarding and existing fixed command. Only canonical raw Ed25519 public key is supported; private keys, options/certificates, malformed/multiple keys rejected. CLI installs fixed restrict forced-command mapping with server-bound Principal; no arbitrary key options. Fingerprint is OpenSSH SHA256 of key wire blob. Existing supported lines and comments preserved byte-for-byte, unknown/ambiguous entries fail closed. Same key/same principal repeated add is idempotent; same active key/different principal denied. A new key may rotate alongside old one; use distinct key material per identity. Revoke exact principal/fingerprint; does not delete identity or alter Repo grants. Repeated revoke of an entirely absent fingerprint confirms desired absence after fsync of selected file and directory; it does not assert a previous binding. Another Principal’s active matching fingerprint is rejected without modifying the file.

Root-only stable lock, same-directory exclusive temporary file, validated existing inode, fsync file, atomic rename and fsync directory. Concurrent manual edits outside management lock are forbidden; no SSH daemon config changes. Key listing/revocation remain local during DB outage. Removing key prevents new authenticating sessions using it, not termination of already authenticated sessions; revoke corresponding Repository roles and/or fence sessions for immediate authority denial. Never assume revocation erases downloaded files.

Validation: parser negatives, duplicate/cross-principal, exact revoke, preservation, real disposable PostgreSQL bootstrap vs runtime INSERT denial; actual OpenSSH two key rotation and one-principal identity, no initial Repo grant, grant enables reads, revoke one key prevents new sessions while other remains valid, separate Repo revocation stops it. No actual operator identities or production SSH config affected. DotHub remains future UI/API adapter.

## Review correction
The same locked publication path verifies selected inode before/after file and directory durability barriers. Rename followed by directory fsync failure returns INCOMPLETE; repeating exact revoke verifies actual absence and re-establishes durability, and refuses a fingerprint now bound to a different Principal. No added ledger. Tests inject failure at the actual post-rename directory sync and at retry, then recover and prove unrelated bytes unchanged. PostgreSQL UUID cursor pages match the complete stable directory, worst-size JSON page is independently bounded, and real CLI creation with /dev/full response sink is reconciled through multiple pages without repeating create.

Human, JSON and JSONL outputs all return nonzero INCOMPLETE (exit 5) on failed/short output writes, including lost NEXT_AFTER. Real /dev/full creation tests both formats and reconciles each accepted identity exactly once via list.

## Optional remote extension (proposal only)

The root-local commands above remain the supported host custody and offline
recovery path. [ARM-01C](ARM-01C-key-helper-threat-review.md) proposes a
separate authenticated management route with nonroot Principal operations
and a narrowly qualified ordinary-key writer. It does not expose management
enrollment, change Key/Principal/Repository role semantics, or authorize
implementation before independent security design review. The proposed
remote writer requires a persistent, bounded custody audit and a reviewed
inert launcher proof. Audit damage or a disabled remote feature does not
affect trusted host-local offline ordinary-key revocation.
