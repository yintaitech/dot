//go:build linux

package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

func fixtureRoot(t *testing.T) (string, *Root) {
	t.Helper()
	base := os.Getenv("DOT_E0_FS_ROOT")
	if base == "" {
		t.Skip("explicit disposable ext4 fixture required")
	}
	dir, err := os.MkdirTemp(base, "dot-workspace-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	id, err := ObserveRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := OpenRoot(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return dir, r
}

func TestAnchoredReadAndList(t *testing.T) {
	dir, r := fixtureRoot(t)
	for name, data := range map[string][]byte{
		"A": {0, 255}, "a": {}, "汉字": {1},
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := r.ReadFile(name, history.MaxAssetBytes)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal(name, got, err)
		}
	}
	names, err := r.List(".", 3)
	if err != nil || !reflect.DeepEqual(names, []string{"A", "a", "汉字"}) {
		t.Fatal(names, err)
	}
	if _, err = r.List(".", 2); !errors.Is(err, history.ErrLimit) {
		t.Fatal("entry limit", err)
	}
	if _, err = r.ReadFile("A", 1); !errors.Is(err, history.ErrLimit) {
		t.Fatal("byte limit", err)
	}
	if _, err = r.ReadFile("../escape", 10); err == nil {
		t.Fatal("path traversal accepted")
	}
}

func TestRejectUnsafeEntries(t *testing.T) {
	dir, r := fixtureRoot(t)
	p := filepath.Join(dir, "file")
	if err := os.WriteFile(p, []byte("bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(p, filepath.Join(dir, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "dirlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".dotignore"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"file", "hard", "link", "fifo", "dirlink/file", ".dotignore"} {
		if _, err := r.ReadFile(path, history.MaxAssetBytes); err == nil {
			t.Fatal("unsafe entry accepted", path)
		}
	}
	for _, path := range []string{"dirlink", ".dotignore"} {
		if _, err := r.List(path, 10); err == nil {
			t.Fatal("unsafe directory accepted", path)
		}
	}
}

func TestRejectRootReplacement(t *testing.T) {
	dir, r := fixtureRoot(t)
	old := dir + "-old"
	if err := os.Rename(dir, old); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(old) })
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.Check(); !errors.Is(err, ErrUnsafe) {
		t.Fatal("replaced root", err)
	}
	if _, err := OpenRoot(dir, r.id); !errors.Is(err, ErrUnsafe) {
		t.Fatal("stale registration", err)
	}
	alias := dir + "-alias"
	if err := os.Symlink(old, alias); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(alias) })
	if _, err := ObserveRoot(alias); err == nil {
		t.Fatal("symlink root accepted")
	}
}
