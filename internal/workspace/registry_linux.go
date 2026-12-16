//go:build linux

package workspace

import (
	"io"
	"os"

	"github.com/yintaitech/dot/internal/e4metrics"
	"golang.org/x/sys/unix"
)

// The registry is provisioned by the trusted host, outside every live root.
// Its state and lock are never reconstructed from a missing registry.
// This initial registration slice supports existing empty roots only.
type registration struct {
	Workspace string       `json:"workspace_uuid"`
	RootPath  string       `json:"root_path"`
	Root      diskRoot     `json:"root"`
	Slot      *diskRoot    `json:"slot"`
	Initial   *stateRecord `json:"initial"`
}

func syncDir(r *Root) error {
	fd, err := r.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	syncSpan := e4metrics.Start("workspace_directory_fsync")
	err = unix.Fsync(fd)
	syncSpan.Done()
	if err != nil {
		return err
	}
	return r.Check()
}

func createProtectedFile(r *Root, name string, data []byte) error {
	if name != "lock" && name != "state" {
		return ErrUnsafe
	}
	if err := r.Check(); err != nil {
		return err
	}
	fd, err := unix.Openat(r.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	n, err := f.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	syncSpan := e4metrics.Start("workspace_file_fsync")
	err = f.Sync()
	syncSpan.Done()
	if err != nil {
		return err
	}
	st, err := stat(fd)
	if err != nil {
		return err
	}
	return r.checkPath(name, st)
}
