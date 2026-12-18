//go:build linux

package hostconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

const ARMKeyHelperExecutable = "/opt/dot/libexec/dot-key-helper"

type ARMKeyIntent struct {
	Version            string `json:"version"`
	Operation          string `json:"operation"`
	Attempt            string `json:"attempt_id"`
	Authority          string `json:"authority_id"`
	Activation         string `json:"activation_id"`
	Actor              string `json:"actor_principal_id"`
	ManagerFingerprint string `json:"manager_fingerprint"`
	Enrollment         string `json:"enrollment_id"`
	Target             string `json:"target_principal_id"`
	PublicKey          string `json:"public_key,omitempty"`
	Fingerprint        string `json:"fingerprint,omitempty"`
}

func (i ARMKeyIntent) ParsedKey() (PrincipalKey, bool) {
	var empty PrincipalKey
	if i.Version != "1" || !canonicalPrincipal(i.Attempt) || !validUUID(i.Authority) || !validUUID(i.Activation) ||
		!canonicalPrincipal(i.Actor) || !ValidKeyFingerprint(i.ManagerFingerprint) ||
		!canonicalPrincipal(i.Enrollment) || !canonicalPrincipal(i.Target) {
		return empty, false
	}
	switch i.Operation {
	case "add":
		if i.Fingerprint != "" {
			return empty, false
		}
		k, e := parsePublicKey([]byte("ssh-ed25519 " + i.PublicKey))
		return k, e == nil && k.blob == i.PublicKey
	case "revoke":
		return empty, i.PublicKey == "" && ValidKeyFingerprint(i.Fingerprint)
	case "list":
		return empty, i.PublicKey == "" && i.Fingerprint == ""
	}
	return empty, false
}

func (k PrincipalKey) PublicBlob() string { return k.blob }

// ARMKeyEnabled verifies protected gate and exact fixed package, not mere file
// presence. The independent entry point repeats this before admission.
func ARMKeyEnabled(a, b string) bool {
	_, digest := loadARMFeatureGates(a, b)
	if digest == "" {
		return false
	}
	dir, e := openRootDir("/opt/dot/libexec")
	if e != nil {
		return false
	}
	defer unix.Close(dir)
	f, e := openRootFile(dir, "dot-key-helper", 0022)
	if e != nil {
		return false
	}
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Gid != 0 || st.Mode&07777 != 0755 || st.Size <= 0 || st.Size > 64<<20 {
		return false
	}
	e4metrics.Count("arm_helper_digest_checks", 1)
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, 64<<20+1))
	return e == nil && n == st.Size && selectedKeyFileAt(dir, "dot-key-helper", st) && hex.EncodeToString(h.Sum(nil)) == digest
}

func waitARMOrdinaryLock(ctx context.Context, dir int) (*os.File, error) {
	fd, e := unix.Openat(dir, "authorized_keys.lock", unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, ErrConfig
	}
	f := os.NewFile(uintptr(fd), "authorized_keys.lock")
	var st, now unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Gid != 0 || st.Nlink != 1 || st.Mode != (unix.S_IFREG|0600) {
		f.Close()
		return nil, ErrConfig
	}
	for {
		e = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if e == nil {
			break
		}
		if e != unix.EWOULDBLOCK && e != unix.EAGAIN {
			f.Close()
			return nil, ErrConfig
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ErrManagementBusy
		case <-time.After(10 * time.Millisecond):
		}
	}
	if unix.Fstatat(dir, "authorized_keys.lock", &now, unix.AT_SYMLINK_NOFOLLOW) != nil || now.Dev != st.Dev || now.Ino != st.Ino {
		f.Close()
		return nil, ErrConfig
	}
	return f, nil
}

// RunARMOrdinaryKey is for the privileged helper entry only. Known statuses
// are returned only when their meaning is provable; an empty status means
// the caller cannot know acceptance and must not repeat blindly.
func RunARMOrdinaryKey(ctx context.Context, i ARMKeyIntent) (string, []PrincipalKey) {
	denied := "DENIED_OR_UNAVAILABLE"
	key, ok := i.ParsedKey()
	if !ok || os.Getuid() != 0 || os.Geteuid() != 0 || !ARMKeyEnabled(i.Authority, i.Activation) {
		return denied, nil
	}
	b, e := LoadARMBinding(i.Authority, i.Activation)
	if e != nil || b == nil {
		return denied, nil
	}
	raw, e := readARMFile("authority.json", 0137)
	if e != nil {
		return denied, nil
	}
	c, e := parseAuthority(raw, true)
	if e != nil || c.AuthorityID != i.Authority || c.ActivationID != i.Activation {
		return denied, nil
	}
	url, e := LoadBootstrapURL()
	if e != nil {
		return denied, nil
	}
	cfg, e := pgx.ParseConfig(url)
	// Reject a wrong endpoint before even opening a connection or sending
	// Bootstrap authentication material. The actual identity is rechecked
	// after TLS under the fixed role.
	if e != nil || b.verifyConfig(cfg) != nil {
		return denied, nil
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.RuntimeParams["statement_timeout"] = "2s"
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	conn, e := pgx.ConnectConfig(ctx, cfg)
	if e != nil {
		return denied, nil
	}
	defer conn.Close(ctx)
	if _, e = conn.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil || b.Verify(ctx, conn, "dot_bootstrap") != nil {
		return denied, nil
	}
	if armKeyReviewHook("pre-admit") != nil {
		return denied, nil
	}
	dir, e := openRootDir("/etc/dot")
	if e != nil {
		return denied, nil
	}
	defer unix.Close(dir)
	guardCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	management, e := waitManagementAt(guardCtx, dir, i.Operation != "list", true)
	if errors.Is(e, ErrManagementBusy) {
		return "RETRYABLE", nil
	}
	if e != nil {
		return denied, nil
	}
	defer management.Close()
	defer e4metrics.Start("arm_helper_management_guard_held").Done()
	ordinary, e := waitARMOrdinaryLock(guardCtx, dir)
	if errors.Is(e, ErrManagementBusy) {
		return "RETRYABLE", nil
	}
	if e != nil {
		return denied, nil
	}
	defer ordinary.Close()
	cancel()
	if !ARMKeyEnabled(i.Authority, i.Activation) {
		return denied, nil
	}
	current, e := LoadARMBinding(i.Authority, i.Activation)
	if e != nil || current == nil || *current != *b || b.Verify(ctx, conn, "dot_bootstrap") != nil {
		return denied, nil
	}
	entries, e := readManagementAt(dir)
	if e != nil {
		return denied, nil
	}
	eligible, collision := false, false
	for _, entry := range entries {
		eligible = eligible || (entry.Principal == i.Actor && entry.Fingerprint == i.ManagerFingerprint && entry.Enrollment == i.Enrollment)
		collision = collision || (i.Operation == "add" && entry.Fingerprint == key.Fingerprint)
	}
	if !eligible {
		return denied, nil
	}
	tx, e := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if e != nil {
		return denied, nil
	}
	defer tx.Rollback(ctx)
	if e = tx.QueryRow(ctx, `SELECT
  EXISTS (SELECT 1 FROM dot.principals WHERE principal_id=$1::text::uuid AND retired_at IS NULL)
  AND EXISTS (SELECT 1 FROM dot.principals WHERE principal_id=$2::text::uuid AND retired_at IS NULL)`, i.Actor, i.Target).Scan(&eligible); e != nil || !eligible || tx.Commit(ctx) != nil {
		return denied, nil
	}
	if collision {
		return "CONFLICT", nil
	}
	f, old, original, e := readKeyAt(dir, authorizedKeysName)
	if e != nil {
		return denied, nil
	}
	defer f.Close()
	if old.Gid != 0 || !selectedKeyFileAt(dir, authorizedKeysName, old) {
		return denied, nil
	}
	next, keys, e := editAuthorizedKeys(original, i.Operation, i.Target, key, i.Fingerprint)
	if errors.Is(e, ErrKeyConflict) {
		return "CONFLICT", nil
	}
	if errors.Is(e, history.ErrLimit) {
		return "LIMIT_EXCEEDED", nil
	}
	if e != nil {
		return denied, nil
	}
	if len(keys) > 100000 || len(next) > maxAuthorizedKeys {
		return "LIMIT_EXCEEDED", nil
	}
	audit, e := openARMKeyAudit()
	if e != nil {
		return denied, nil
	}
	defer audit.close()
	r := armAuditRecord{Attempt: i.Attempt, Actor: i.Actor, Target: i.Target, Operation: i.Operation, Fingerprint: i.Fingerprint, Disposition: "ADMITTED"}
	if i.Operation == "add" {
		r.Fingerprint = key.Fingerprint
	}
	if audit.fence() != nil || audit.append(r) != nil {
		return denied, nil
	}
	r.Disposition = "OK"
	dfd, e := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	switch {
	case ctx.Err() != nil || e != nil:
		r.Disposition = denied
	default:
		defer unix.Close(dfd)
		if e = publishKeyFile(dir, dfd, authorizedKeysName, f, old, original, next, i.Operation != "list", func(fd int) error {
			if e := armKeyReviewHook("key-directory-sync"); e != nil {
				return e
			}
			return unix.Fsync(fd)
		}); e != nil {
			r.Disposition = denied
			if errors.Is(e, ErrKeyUncertain) {
				r.Disposition = "UNKNOWN"
			}
		}
	}
	if audit.append(r) != nil || r.Disposition == "UNKNOWN" || audit.unfence() != nil {
		return "", nil
	}
	if r.Disposition != "OK" {
		return r.Disposition, nil
	}
	return "OK", keys
}
