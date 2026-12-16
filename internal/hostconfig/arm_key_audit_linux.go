//go:build linux

package hostconfig

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/yintaitech/dot/internal/e4metrics"
	"golang.org/x/sys/unix"
)

const (
	armAuditPath        = "/var/log/dot"
	armAuditName        = "arm-key-audit.jsonl"
	armAuditFence       = ".arm-key-audit-inflight"
	armAuditLimit       = 16 << 20
	armAuditRecordLimit = 1024
)

type armAuditRecord struct {
	Attempt     string `json:"attempt_id"`
	UTC         string `json:"utc"`
	Actor       string `json:"actor_principal_id"`
	Target      string `json:"target_principal_id"`
	Operation   string `json:"operation"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Disposition string `json:"disposition"`
}

func (r armAuditRecord) valid() bool {
	t, e := time.Parse(time.RFC3339Nano, r.UTC)
	if e != nil || t.UTC().Format(time.RFC3339Nano) != r.UTC || !canonicalPrincipal(r.Attempt) || !canonicalPrincipal(r.Actor) || !canonicalPrincipal(r.Target) {
		return false
	}
	switch r.Operation {
	case "add", "revoke":
		if !ValidKeyFingerprint(r.Fingerprint) {
			return false
		}
	case "list":
		if r.Fingerprint != "" {
			return false
		}
	default:
		return false
	}
	switch r.Disposition {
	case "ADMITTED", "OK", "CONFLICT", "LIMIT_EXCEEDED", "DENIED_OR_UNAVAILABLE", "UNKNOWN":
		return true
	}
	return false
}

func validateARMAudit(r io.Reader) error {
	defer e4metrics.Start("arm_key_audit_scan").Done()
	b := bufio.NewReaderSize(r, armAuditRecordLimit)
	var admit armAuditRecord
	for {
		line, e := b.ReadSlice('\n')
		if e == io.EOF && len(line) == 0 && admit.Attempt == "" {
			return nil
		}
		if e != nil || len(line) > armAuditRecordLimit {
			return ErrConfig
		}
		var next armAuditRecord
		if json.Unmarshal(line, &next) != nil || !next.valid() {
			return ErrConfig
		}
		canonical, _ := json.Marshal(next)
		if !bytes.Equal(canonical, line[:len(line)-1]) {
			return ErrConfig
		}
		if admit.Attempt == "" {
			if next.Disposition != "ADMITTED" {
				return ErrConfig
			}
			admit = next
			continue
		}
		if next.Disposition == "ADMITTED" || next.Attempt != admit.Attempt || next.Actor != admit.Actor ||
			next.Target != admit.Target || next.Operation != admit.Operation || next.Fingerprint != admit.Fingerprint {
			return ErrConfig
		}
		admit = armAuditRecord{}
	}
}

type armKeyAudit struct {
	dir int
	f   *os.File
	st  unix.Stat_t
}

func openARMKeyAudit() (*armKeyAudit, error) {
	dir, e := openRootDir(armAuditPath)
	if e != nil {
		return nil, e
	}
	var st unix.Stat_t
	var selected, parent, fileMount unix.Statx_t
	var fs unix.Statfs_t
	if unix.Fstat(dir, &st) != nil || st.Gid != 0 || st.Mode&07777 != 0700 ||
		unix.Fstatfs(dir, &fs) != nil || fs.Type != unix.EXT4_SUPER_MAGIC ||
		unix.Statx(dir, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &selected) != nil ||
		unix.Statx(unix.AT_FDCWD, "/var/log", unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &parent) != nil ||
		selected.Mask&unix.STATX_MNT_ID == 0 || parent.Mask&unix.STATX_MNT_ID == 0 || selected.Mnt_id == parent.Mnt_id {
		unix.Close(dir)
		return nil, ErrConfig
	}
	var fence unix.Stat_t
	if unix.Fstatat(dir, armAuditFence, &fence, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
		unix.Close(dir)
		return nil, ErrConfig
	}
	fd, e := unix.Openat(dir, armAuditName, unix.O_RDWR|unix.O_APPEND|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		unix.Close(dir)
		return nil, ErrConfig
	}
	a := &armKeyAudit{dir: dir, f: os.NewFile(uintptr(fd), armAuditName)}
	if unix.Fstat(fd, &a.st) != nil ||
		unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &fileMount) != nil ||
		fileMount.Mask&unix.STATX_MNT_ID == 0 || fileMount.Mnt_id != selected.Mnt_id || a.st.Uid != 0 || a.st.Gid != 0 || a.st.Nlink != 1 ||
		a.st.Mode != (unix.S_IFREG|0600) || a.st.Size < 0 || a.st.Size > armAuditLimit-2*armAuditRecordLimit ||
		!a.selected() || validateARMAudit(io.NewSectionReader(a.f, 0, a.st.Size)) != nil ||
		reserveARMAudit(fd, a.st.Size) != nil {
		a.close()
		return nil, ErrConfig
	}
	return a, nil
}

func (a *armKeyAudit) close() { a.f.Close(); unix.Close(a.dir) }

func (a *armKeyAudit) selected() bool {
	var current unix.Stat_t
	return unix.Fstatat(a.dir, armAuditName, &current, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		current.Dev == a.st.Dev && current.Ino == a.st.Ino && current.Uid == a.st.Uid &&
		current.Gid == a.st.Gid && current.Nlink == 1 && current.Mode == a.st.Mode &&
		current.Size == a.st.Size
}

func (a *armKeyAudit) append(r armAuditRecord) error {
	r.UTC = time.Now().UTC().Format(time.RFC3339Nano)
	if !r.valid() || !a.selected() {
		return ErrConfig
	}
	raw, e := json.Marshal(r)
	if e != nil || len(raw) >= armAuditRecordLimit {
		return ErrConfig
	}
	raw = append(raw, '\n')
	n, e := a.f.Write(raw)
	if e != nil || n != len(raw) {
		return ErrConfig
	}
	a.st.Size += int64(n)
	if r.Disposition != "ADMITTED" && armKeyReviewHook("terminal-sync") != nil {
		return ErrConfig
	}
	if a.f.Sync() != nil || !a.selected() {
		return ErrConfig
	}
	return nil
}

// This empty root-only custody fence is not a receipt or a second log. It
// must be durable before mutation and is removed only after a durable
// terminal. An fsync failure after a full terminal write cannot otherwise
// be distinguished from a valid pair by the next helper process.
func (a *armKeyAudit) fence() error {
	fd, e := unix.Openat(a.dir, armAuditFence, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return ErrConfig
	}
	defer unix.Close(fd)
	if unix.Fsync(fd) != nil {
		return ErrConfig
	}
	return a.syncDirectory()
}
func (a *armKeyAudit) unfence() error {
	if unix.Unlinkat(a.dir, armAuditFence, 0) != nil {
		return ErrConfig
	}
	return a.syncDirectory()
}
func (a *armKeyAudit) syncDirectory() error {
	fd, e := unix.Openat(a.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return ErrConfig
	}
	defer unix.Close(fd)
	return unix.Fsync(fd)
}

// ARMKeyAuditMountReady compares the root startup attestation to the actual
// directory inode/device/mount. Nonroot never opens the root-only audit log.
// The helper separately verifies the currently selected directory and file.
func ARMKeyAuditMountReady() bool {
	run, e := openRootDir("/run")
	if e != nil {
		return false
	}
	defer unix.Close(run)
	f, e := openRootFile(run, "dot-key-helper-ready", 0133)
	if e != nil {
		return false
	}
	defer f.Close()
	var stamp, s unix.Stat_t
	if unix.Fstat(int(f.Fd()), &stamp) != nil || stamp.Gid != 0 || stamp.Mode&07777 != 0644 {
		return false
	}
	raw, e := io.ReadAll(io.LimitReader(f, 129))
	if e != nil || len(raw) > 128 || !selectedKeyFileAt(run, "dot-key-helper-ready", stamp) {
		return false
	}
	dir, e := openRootDir(armAuditPath)
	if e != nil {
		return false
	}
	defer unix.Close(dir)
	var m unix.Statx_t
	if unix.Fstat(dir, &s) != nil || s.Gid != 0 || s.Mode&07777 != 0700 ||
		unix.Statx(dir, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &m) != nil || m.Mask&unix.STATX_MNT_ID == 0 {
		return false
	}
	return string(raw) == fmt.Sprintf("%d %d %d\n", m.Mnt_id, s.Dev, s.Ino)
}

func reserveARMAudit(fd int, offset int64) error {
	defer e4metrics.Start("arm_key_audit_reserve").Done()
	return unix.Fallocate(fd, unix.FALLOC_FL_KEEP_SIZE, offset, 2*armAuditRecordLimit)
}
