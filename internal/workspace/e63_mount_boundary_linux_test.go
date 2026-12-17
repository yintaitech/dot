//go:build linux

package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestE63ActualExt4MountCrossing(t *testing.T) {
	if os.Getenv("DOT_E6_ENOSPC_FIXTURE") != "1" || os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable paired ext4 mounts only")
	}
	if os.Geteuid() == 0 {
		t.Fatal("must exercise the ordinary non-root reader")
	}
	dir := "/client-fs/work"
	inside := "e63-mounted-control"
	across := "e6-enospc-blocks/" + inside
	var parent, child unix.Statx_t
	for p, st := range map[string]*unix.Statx_t{dir: &parent, filepath.Join(dir, "e6-enospc-blocks"): &child} {
		var fs unix.Statfs_t
		if e := unix.Statfs(p, &fs); e != nil || fs.Type != unix.EXT4_SUPER_MAGIC {
			t.Fatal("fixture is not on supported ext4", p, e, fs.Type)
		}
		if e := unix.Statx(unix.AT_FDCWD, p, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, st); e != nil || st.Mask&unix.STATX_MNT_ID == 0 {
			t.Fatal("could not identify fixture mount", p, e)
		}
	}
	if parent.Mnt_id == child.Mnt_id {
		t.Fatal("not a mount-crossing test")
	}
	control, err := os.ReadFile(filepath.Join(dir, across))
	if err != nil || string(control) != "e63 cross mount witness\n" {
		t.Fatal("fixture must be readable independently", err)
	}
	id, err := ObserveRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	root, err := OpenRoot(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	same, err := root.ReadFile(inside, 64)
	if err != nil || string(same) != "e63 same mount witness\n" {
		t.Fatal("same-mount positive control", err)
	}
	got, err := root.ReadFile(across, 64)
	if !errors.Is(err, unix.EXDEV) || got != nil {
		t.Fatal("mount crossing was not refused before file content", err)
	}
	t.Log("E6_L01_EXT4_MOUNT_CROSSING complete distinct_mount_ids=true unprivileged=true same_mount_control=true cross_mount_exdev=true")
}
