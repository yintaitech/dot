//go:build linux && dot_arm_key_review_fixture

package hostconfig

import (
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// This code is linked only by the isolated fixture build. C3's actual
// launcher, SSH protocol, DB witness and key/audit writes are not replaced.
func armKeyReviewHook(stage string) error {
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		return ErrConfig
	}
	dir, e := openRootDir(armAuditPath)
	if e != nil {
		return nil
	}
	defer unix.Close(dir)
	control, e := openRootFile(dir, ".review-control", 0177)
	if e != nil {
		return nil
	}
	defer control.Close()
	var st unix.Stat_t
	if unix.Fstat(int(control.Fd()), &st) != nil || st.Mode&07777 != 0600 || st.Gid != 0 {
		return ErrConfig
	}
	raw, e := io.ReadAll(io.LimitReader(control, 128))
	if e != nil {
		return ErrConfig
	}
	if string(raw) == stage+"-eio\n" {
		return unix.EIO
	}
	if string(raw) != stage+"-stop\n" {
		return nil
	}
	fd, e := unix.Openat(dir, ".review-stage", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return e
	}
	mark := os.NewFile(uintptr(fd), "review-stage")
	n, e := fmt.Fprintf(mark, "%s %d\n", stage, os.Getpid())
	closeErr := mark.Close()
	if e != nil || closeErr != nil || n <= len(stage) {
		return ErrConfig
	}
	if stage != "pre-admit" {
		return unix.Kill(os.Getpid(), unix.SIGSTOP)
	}
	// Lock acquisition must not race asynchronous SIGSTOP delivery.
	// Stay on this call stack until the fixture explicitly releases it.
	until := time.Now().Add(15 * time.Second)
	expected := fmt.Sprintf("%d\n", os.Getpid())
	for time.Now().Before(until) {
		release, err := openRootFile(dir, ".review-release", 0177)
		if err == nil {
			body, readErr := io.ReadAll(io.LimitReader(release, 64))
			closeErr := release.Close()
			if readErr == nil && closeErr == nil && string(body) == expected {
				fd, err := unix.Openat(dir, ".review-released", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
				if err != nil {
					return ErrConfig
				}
				proof := os.NewFile(uintptr(fd), "review-released")
				n, writeErr := io.WriteString(proof, expected)
				closeErr := proof.Close()
				if n != len(expected) || writeErr != nil || closeErr != nil {
					return ErrConfig
				}
				return nil
			}
			return ErrConfig
		}
		time.Sleep(20 * time.Millisecond)
	}
	return ErrConfig
}
