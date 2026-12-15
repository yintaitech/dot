//go:build linux

package sshtransport

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Only this versioned namespace is reclaimed. Legacy or unrelated
// directories are not inferred to belong to the current implementation.
const transferPrefix = "dot-transfer-v1-"
const maxTransferEntries = 4096

func transferName(name string) bool {
	if !strings.HasPrefix(name, transferPrefix) {
		return false
	}
	suffix := strings.TrimPrefix(name, transferPrefix)
	raw, err := hex.DecodeString(suffix)
	return err == nil && len(raw) == 16 && hex.EncodeToString(raw) == suffix
}

func scratchDir(fd int, device uint64) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&07777 != 0700 ||
		st.Uid != uint32(os.Geteuid()) || (device != 0 && uint64(st.Dev) != device) {
		return ErrAuthority
	}
	return nil
}

func openScratchChild(root *os.File, name string, device uint64) (*os.File, error) {
	fd, err := unix.Openat(int(root.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := scratchDir(fd, device); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func scratchNames(f *os.File, limit int) ([]string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(limit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(names) > limit {
		return nil, ErrAuthority
	}
	return names, nil
}

func scratchFileName(name string) bool {
	if name == "known_hosts" || name == "catalog" {
		return true
	}
	// RunLog creates a regular temporary file and immediately unlinks
	// it. A crash between creation and unlink can leave that name.
	suffix, ok := strings.CutPrefix(name, "log-")
	if !ok || len(suffix) == 0 || len(suffix) > 20 {
		return false
	}
	for _, c := range suffix {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// Reclaim only known regular private single-link files, never recursive
// trees, links, pending records or unknown entries. Caller holds the
// parent namespace lock and an exclusive lease on this scratch inode.
func removeTransferScratch(root, child *os.File, name string, device uint64) error {
	names, err := scratchNames(child, 2)
	if err != nil {
		return err
	}
	fd := int(child.Fd())
	for _, n := range names {
		var st unix.Stat_t
		if !scratchFileName(n) {
			return ErrAuthority
		}
		if err := unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 ||
			st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || uint64(st.Dev) != device {
			return ErrAuthority
		}
	}
	for _, n := range names {
		if err := unix.Unlinkat(fd, n, 0); err != nil {
			return err
		}
	}
	if err := unix.Fsync(fd); err != nil {
		return err
	}
	var current, selected unix.Stat_t
	if err := unix.Fstat(fd, &selected); err != nil {
		return err
	}
	if err := unix.Fstatat(int(root.Fd()), name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if selected.Dev != current.Dev || selected.Ino != current.Ino {
		return ErrAuthority
	}
	if err := unix.Unlinkat(int(root.Fd()), name, unix.AT_REMOVEDIR); err != nil {
		return err
	}
	return unix.Fsync(int(root.Fd()))
}

func reapTransferScratch(root *os.File, device uint64) error {
	names, err := scratchNames(root, maxTransferEntries)
	if err != nil {
		return err
	}
	for _, name := range names {
		if !transferName(name) {
			continue
		}
		child, err := openScratchChild(root, name, device)
		if err != nil {
			return err
		}
		err = unix.Flock(int(child.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if errors.Is(err, unix.EWOULDBLOCK) {
			child.Close()
			continue
		}
		if err == nil {
			err = removeTransferScratch(root, child, name, device)
		}
		child.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// The trusted stage root is isolated by host configuration. Serialize
// only allocation/reclamation, not network operations. A per-directory
// flock is held until release, and the OS releases it on process death.
// Scratch carries no authority result or workspace recovery references.
func newTransferScratch(parent string) (string, func(), error) {
	if !safePath(parent) {
		return "", nil, ErrAuthority
	}
	fd, err := unix.Open(parent, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, err
	}
	root := os.NewFile(uintptr(fd), parent)
	keep := false
	defer func() {
		if !keep {
			root.Close()
		}
	}()
	if err := scratchDir(fd, 0); err != nil {
		return "", nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return "", nil, err
	}
	device := uint64(st.Dev)
	if err := unix.Flock(fd, unix.LOCK_EX); err != nil {
		return "", nil, err
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	if err := reapTransferScratch(root, device); err != nil {
		return "", nil, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", nil, err
	}
	name := transferPrefix + hex.EncodeToString(nonce[:])
	if err := unix.Mkdirat(fd, name, 0700); err != nil {
		return "", nil, err
	}
	child, err := openScratchChild(root, name, device)
	if err != nil {
		return "", nil, err
	}
	if err := unix.Flock(int(child.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		child.Close()
		return "", nil, err
	}
	keep = true
	return filepath.Join(parent, name), func() {
		defer root.Close()
		defer child.Close()
		if unix.Flock(fd, unix.LOCK_EX) == nil {
			defer unix.Flock(fd, unix.LOCK_UN)
			// If cleanup fails, retain evidence. The next acquisition
			// retries or fails closed, without changing a terminal result.
			_ = removeTransferScratch(root, child, name, device)
		}
	}, nil
}
