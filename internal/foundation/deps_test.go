//go:build linux

package foundation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"
)

// Configuration only. No connection to an external database.
func TestDriverConfig(t *testing.T) {
	cfg, err := pgx.ParseConfig("postgres://fixture@localhost:5432/fixture?sslmode=verify-full")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "localhost" || cfg.Database != "fixture" || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify {
		t.Fatal("unexpected PG configuration")
	}
}

// Preflight only, not a power-loss durability or workspace implementation test.
func TestLocalFilesystem(t *testing.T) {
	root := os.Getenv("DOT_E0_FS_ROOT")
	if root == "" {
		t.Skip("explicit disposable filesystem root required")
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(root, &fs); err != nil {
		t.Fatal(err)
	}
	t.Logf("filesystem magic=%#x", fs.Type)
	if fs.Type != unix.EXT4_SUPER_MAGIC {
		t.Fatal("supported ext4 fixture required; verify mount type on host")
	}
	dir, err := os.MkdirTemp(root, "dot-e0-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	d, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(d)
	fd, err := unix.Openat2(d, "one", &unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC, Mode: 0600, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = unix.Write(fd, []byte("exact")); err != nil {
		unix.Close(fd)
		t.Fatal(err)
	}
	if err = unix.Fsync(fd); err != nil {
		unix.Close(fd)
		t.Fatal(err)
	}
	if err = unix.Close(fd); err != nil {
		t.Fatal(err)
	}
	if err = unix.Fsync(d); err != nil {
		t.Fatal(err)
	}
	if err = unix.Renameat2(d, "one", d, "two", unix.RENAME_NOREPLACE); err != nil {
		t.Fatal(err)
	}
	if err = unix.Fsync(d); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "two")); err != nil || string(b) != "exact" {
		t.Fatalf("read: %q %v", b, err)
	}
	if err = os.Symlink("two", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if fd, err := unix.Openat2(d, "link", &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS}); err == nil {
		unix.Close(fd)
		t.Fatal("symlink followed")
	} else if !errors.Is(err, unix.ELOOP) {
		t.Fatal(err)
	}
	a, err := unix.Openat(d, "two", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(a)
	b, err := unix.Openat(d, "two", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(b)
	if err = unix.Flock(a, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err = unix.Flock(b, unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatalf("expected conflict: %v", err)
	}
	if err = unix.Flock(a, unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err = unix.Flock(b, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}
