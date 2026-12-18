//go:build linux

package hostconfig

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

const managementKeys = "management_authorized_keys"
const managementLock = "management_authorized_keys.lock"
const managementPrefix = `restrict,command="/opt/dot/bin/dot serve-management --principal `
const ManagementCommand = "/opt/dot/bin/dot serve-management"

var ErrManagementBusy = fmt.Errorf("management admission guard busy")

type ManagementKey struct {
	PrincipalKey
	Enrollment string `json:"enrollment_id"`
}

func (m ManagementKey) line() string {
	return managementPrefix + m.Principal + " --fingerprint " + m.Fingerprint + " --enrollment " + m.Enrollment + `" ` + m.Algorithm + " " + m.blob + "\n"
}
func parseManagementKeys(raw []byte) ([]ManagementKey, error) {
	out := []ManagementKey{}
	seen := map[string]bool{}
	enrollmentIDs := map[string]bool{}
	if len(raw) > maxAuthorizedKeys || (len(raw) > 0 && raw[len(raw)-1] != '\n') {
		return nil, ErrConfig
	}
	for _, line := range bytes.SplitAfter(raw, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		raw := string(line)
		body, ok := strings.CutPrefix(raw, managementPrefix)
		args, pub, closed := strings.Cut(body, `" `)
		t := strings.Split(args, " ")
		if !ok || !closed || len(t) != 5 || t[1] != "--fingerprint" || t[3] != "--enrollment" ||
			!canonicalPrincipal(t[0]) || !canonicalPrincipal(t[4]) {
			return nil, ErrConfig
		}
		key, e := parsePublicKey([]byte(pub))
		if e != nil || key.Fingerprint != t[2] || seen[key.Fingerprint] || enrollmentIDs[t[4]] {
			return nil, ErrConfig
		}
		key.Principal = t[0]
		x := ManagementKey{PrincipalKey: key, Enrollment: t[4]}
		if x.line() != raw {
			return nil, ErrConfig
		}
		seen[key.Fingerprint] = true
		enrollmentIDs[t[4]] = true
		out = append(out, x)
	}
	return out, nil
}
func readKeyAt(dir int, name string) (*os.File, unix.Stat_t, []byte, error) {
	var st unix.Stat_t
	f, e := openRootFile(dir, name, 0133)
	if e != nil {
		return nil, st, nil, e
	}
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&07777 != 0644 || st.Size < 0 || st.Size > maxAuthorizedKeys {
		f.Close()
		return nil, st, nil, ErrConfig
	}
	raw, e := io.ReadAll(io.LimitReader(f, maxAuthorizedKeys+1))
	if e != nil || int64(len(raw)) != st.Size {
		f.Close()
		return nil, st, nil, ErrConfig
	}
	return f, st, raw, nil
}
func readManagementAt(dir int) ([]ManagementKey, error) {
	f, _, raw, e := readKeyAt(dir, managementKeys)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return parseManagementKeys(raw)
}
func lockManagementAt(dir int, exclusive, required bool) (*os.File, error) {
	return waitManagementAt(context.Background(), dir, exclusive, required)
}

func waitManagementAt(ctx context.Context, dir int, exclusive, required bool) (*os.File, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	fd, e := unix.Openat(dir, managementLock, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if e == unix.ENOENT && !required {
		var st unix.Stat_t
		if unix.Fstatat(dir, managementKeys, &st, unix.AT_SYMLINK_NOFOLLOW) == unix.ENOENT {
			return nil, nil
		}
	}
	if e != nil {
		return nil, ErrConfig
	}
	f := os.NewFile(uintptr(fd), managementLock)
	var locked, current unix.Stat_t
	if unix.Fstat(fd, &locked) != nil || locked.Uid != 0 || locked.Nlink != 1 ||
		locked.Mode&unix.S_IFMT != unix.S_IFREG || locked.Mode&07777 != 0644 {
		f.Close()
		return nil, ErrConfig
	}
	mode := unix.LOCK_SH
	if exclusive {
		mode = unix.LOCK_EX
	}
	wait, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	for {
		e = unix.Flock(fd, mode|unix.LOCK_NB)
		if e == nil {
			break
		}
		if e != unix.EWOULDBLOCK && e != unix.EINTR {
			f.Close()
			return nil, ErrConfig
		}
		select {
		case <-wait.Done():
			f.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrManagementBusy
		case <-time.After(10 * time.Millisecond):
		}
	}

	if unix.Fstatat(dir, managementLock, &current, unix.AT_SYMLINK_NOFOLLOW) != nil || current.Dev != locked.Dev || current.Ino != locked.Ino {
		f.Close()
		return nil, ErrConfig
	}
	return f, nil
}
func WithManagementEnrollment(ctx context.Context, principal, fingerprint, enrollment string, f func() error) error {
	dir, e := openRootDir("/etc/dot")
	if e != nil {
		return e
	}
	defer unix.Close(dir)
	lock, e := waitManagementAt(ctx, dir, false, true)
	if e != nil {
		return e
	}
	defer lock.Close()
	defer e4metrics.Start("arm_management_guard_held").Done()
	entries, e := readManagementAt(dir)
	if e != nil {
		return e
	}
	for _, x := range entries {
		if x.Principal == principal && x.Fingerprint == fingerprint && x.Enrollment == enrollment {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return f()
		}
	}
	return ErrConfig
}

// EnsureNoManagementEnrollment is called while the caller holds the shared
// management admission lock. Management enrollments cannot change until the
// Principal transaction completes.
func EnsureNoManagementEnrollment(target string) error {
	dir, e := openRootDir("/etc/dot")
	if e != nil {
		return e
	}
	defer unix.Close(dir)
	entries, e := readManagementAt(dir)
	if e != nil {
		return e
	}
	for _, x := range entries {
		if x.Principal == target {
			return ErrConfig
		}
	}
	return nil
}
func ManageAuthorityKeys(op, principal string, key PrincipalKey, fingerprint string, active func() error) ([]ManagementKey, error) {
	if os.Geteuid() != 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "" {
		return nil, ErrConfig
	}
	if (op != "list" && !canonicalPrincipal(principal)) ||
		(fingerprint != "" && !ValidKeyFingerprint(fingerprint)) {
		return nil, ErrKeyInput
	}
	dir, e := openRootDir("/etc/dot")
	if e != nil {
		return nil, e
	}
	defer unix.Close(dir)
	lock, e := lockManagementAt(dir, op != "list", true)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	f, st, raw, e := readKeyAt(dir, managementKeys)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	entries, e := parseManagementKeys(raw)
	if e != nil {
		return nil, e
	}
	out := []ManagementKey{}
	var next strings.Builder
	switch op {
	case "list":
		return entries, nil
	case "grant":
		// Retirement holds the shared management lock through its database commit.
		// Check eligibility under the exclusive lock, not before acquiring it.
		if active == nil || active() != nil {
			return nil, ErrConfig
		}
		k, e := parsePublicKey([]byte(key.Algorithm + " " + key.blob))
		if e != nil || k.Fingerprint != key.Fingerprint {
			return nil, ErrKeyInput
		}
		ordinary, _, data, e := readKeyAt(dir, authorizedKeysName)
		if e != nil {
			return nil, e
		}
		ordinary.Close()
		lines, e := parseAuthorizedKeys(data)
		if e != nil {
			return nil, e
		}
		for _, x := range lines {
			if x.key != nil && x.key.Fingerprint == key.Fingerprint {
				return nil, ErrKeyConflict
			}
		}
		for _, x := range entries {
			if x.Fingerprint == key.Fingerprint {
				if x.Principal != principal {
					return nil, ErrKeyConflict
				}
				out = append(out, x)
			}
			next.WriteString(x.line())
		}
		if len(out) == 0 {
			id, e := history.AllocateUUID()
			if e != nil {
				return nil, e
			}
			k.Principal = principal
			x := ManagementKey{PrincipalKey: k, Enrollment: fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])}
			out = append(out, x)
			next.WriteString(x.line())
		}
	case "revoke":
		for _, x := range entries {
			if fingerprint != "" && x.Fingerprint == fingerprint && x.Principal != principal {
				return nil, ErrKeyConflict
			}
			if x.Principal == principal && (fingerprint == "" || x.Fingerprint == fingerprint) {
				out = append(out, x)
			} else {
				next.WriteString(x.line())
			}
		}
	default:
		return nil, ErrKeyInput
	}
	if next.Len() > maxAuthorizedKeys {
		return nil, ErrConfig
	}
	dfd, e := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, ErrConfig
	}
	defer unix.Close(dfd)
	if e = publishKeyFile(dir, dfd, managementKeys, f, st, raw, []byte(next.String()), true, unix.Fsync); e != nil {
		return nil, e
	}
	return out, nil
}
