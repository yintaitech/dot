//go:build linux

// Package workspace implements protected local filesystem primitives.
// The caller must hold the registered workspace lock and actually quiesce
// editors. These change detectors are not a substitute for that boundary.
package workspace

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

var ErrUnsafe = errors.New("unsafe or changed workspace")

// RootIdentity must be retained in protected registration, not inferred
// from live contents during an ordinary scan. Mount identity is checked
// within the current boot; restart registration policy is a separate layer.
type RootIdentity struct {
	Device uint64
	Inode  uint64
	Mount  uint64
}

type Root struct {
	fd   int
	path string
	id   RootIdentity
	// A child is an already anchored physical directory, not a new asset root.
	child bool
}

func identity(fd int) (RootIdentity, error) {
	var st unix.Stat_t
	var sx unix.Statx_t
	var fs unix.Statfs_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR ||
		unix.Fstatfs(fd, &fs) != nil || fs.Type != unix.EXT4_SUPER_MAGIC ||
		unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &sx) != nil ||
		sx.Mask&unix.STATX_MNT_ID == 0 {
		return RootIdentity{}, ErrUnsafe
	}
	return RootIdentity{uint64(st.Dev), st.Ino, sx.Mnt_id}, nil
}

func openAbsolute(path string) (int, RootIdentity, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return -1, RootIdentity{}, ErrUnsafe
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return -1, RootIdentity{}, err
	}
	id, err := identity(fd)
	if err != nil {
		unix.Close(fd)
		return -1, RootIdentity{}, err
	}
	return fd, id, nil
}

// ObserveRoot is only a registration-time observation, not registration
// or authorization to adopt existing files.
func ObserveRoot(path string) (RootIdentity, error) {
	fd, id, err := openAbsolute(path)
	if err != nil {
		return RootIdentity{}, err
	}
	unix.Close(fd)
	return id, nil
}

func OpenRoot(path string, expected RootIdentity) (*Root, error) {
	fd, id, err := openAbsolute(path)
	if err != nil {
		return nil, err
	}
	if id != expected {
		unix.Close(fd)
		return nil, ErrUnsafe
	}
	return &Root{fd: fd, path: path, id: id}, nil
}

func (r *Root) Close() error {
	if r.fd < 0 {
		return nil
	}
	fd := r.fd
	r.fd = -1
	return unix.Close(fd)
}

func (r *Root) Check() error {
	if r.fd < 0 {
		return ErrUnsafe
	}
	id, err := identity(r.fd)
	if err != nil || id != r.id {
		return ErrUnsafe
	}
	fd, current, err := openAbsolute(r.path)
	if err != nil {
		return ErrUnsafe
	}
	unix.Close(fd)
	if current != r.id {
		return ErrUnsafe
	}
	return nil
}

const resolve = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV

func (r *Root) validateRelative(path string) error {
	if r.child {
		return history.ValidateRelativePath(path)
	}
	return history.ValidatePath(path)
}

func (r *Root) open(path string, flags uint64) (int, error) {
	if err := r.Check(); err != nil {
		return -1, err
	}
	if path != "." {
		if err := r.validateRelative(path); err != nil {
			return -1, ErrUnsafe
		}
	}
	return unix.Openat2(r.fd, path, &unix.OpenHow{Flags: flags | unix.O_CLOEXEC, Resolve: resolve})
}

func stat(fd int) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := unix.Fstat(fd, &st)
	return st, err
}

func stable(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode &&
		a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// checkPath detects replacement or relocation between opening and reading.
// Trusted writer quiescence remains mandatory across the whole scan.
func (r *Root) checkPath(path string, before unix.Stat_t) error {
	fd, err := r.open(path, unix.O_PATH)
	if err != nil {
		return ErrUnsafe
	}
	defer unix.Close(fd)
	after, err := stat(fd)
	if err != nil || !stable(before, after) {
		return ErrUnsafe
	}
	return nil
}

// ReadFile reads one exact bounded regular file. O_PATH inspects the pinned
// inode without opening devices/FIFOs; reopening that kernel fd through
// procfs is deliberate and never follows a workspace-controlled symlink.
func (r *Root) ReadFile(path string, max uint64) ([]byte, error) {
	if path == "." || max > history.MaxAssetBytes {
		return nil, ErrUnsafe
	}
	if !r.child && path == ".dotignore" && max > history.MaxRuleBytes {
		max = history.MaxRuleBytes
	}
	fd, err := r.open(path, unix.O_PATH)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	before, err := stat(fd)
	if err != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 || before.Size < 0 {
		return nil, ErrUnsafe
	}
	if uint64(before.Size) > max {
		return nil, history.ErrLimit
	}
	var fs unix.Statfs_t
	if unix.Statfs("/proc/self/fd", &fs) != nil || fs.Type != unix.PROC_SUPER_MAGIC {
		return nil, ErrUnsafe
	}
	readFD, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(readFD), "workspace-asset")
	defer f.Close()
	opened, err := stat(readFD)
	if err != nil || !stable(before, opened) {
		return nil, ErrUnsafe
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(data)) > max {
		return nil, history.ErrLimit
	}
	after, err := stat(readFD)
	if err != nil || !stable(before, after) || int64(len(data)) != before.Size {
		return nil, ErrUnsafe
	}
	if err = r.checkPath(path, before); err != nil {
		return nil, err
	}
	return data, nil
}

// List returns bounded exact entry names, including ignored entries. The
// full scanner must share one remaining entry budget across all directories.
func (r *Root) List(path string, remaining int) ([]string, error) {
	return r.listBounded(path, remaining, history.MaxEntries)
}

// listBounded is also used by the protected registry namespace, whose entry
// limit is independent of a single Strand scan.
func (r *Root) listBounded(path string, remaining, maximum int) ([]string, error) {
	if remaining < 0 || remaining > maximum || !r.child && path == ".dotignore" {
		return nil, ErrUnsafe
	}
	fd, err := r.open(path, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "workspace-directory")
	defer f.Close()
	before, err := stat(fd)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for {
		part, err := f.Readdirnames(min(256, remaining-len(names)+1))
		if len(part) > remaining-len(names) {
			return nil, history.ErrLimit
		}
		for _, name := range part {
			logical := name
			if path != "." {
				logical = path + "/" + name
			}
			if r.validateRelative(logical) != nil {
				return nil, ErrUnsafe
			}
		}
		names = append(names, part...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(part) == 0 {
			return nil, ErrUnsafe
		}
	}
	after, err := stat(fd)
	if err != nil || !stable(before, after) {
		return nil, ErrUnsafe
	}
	if err = r.checkPath(path, before); err != nil {
		return nil, err
	}
	sort.Strings(names)
	for i := 1; i < len(names); i++ {
		if names[i-1] == names[i] {
			return nil, ErrUnsafe
		}
	}
	return names, nil
}
