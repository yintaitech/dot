//go:build linux

package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscardPrivateCloneExactOwnedTree(t *testing.T) {
	parentPath, parent := fixtureRoot(t)
	target := filepath.Join(parentPath, "customer")
	if e := os.Mkdir(target, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(target, "facts.md"), []byte("preserve"), 0600); e != nil {
		t.Fatal(e)
	}
	tmp, e := os.MkdirTemp(parentPath, ".dot-init-")
	if e != nil {
		t.Fatal(e)
	}
	private, e := openLocalRoot(tmp)
	if e != nil {
		t.Fatal(e)
	}
	defer private.Close()
	if e = os.Symlink(target, filepath.Join(tmp, "link")); e != nil {
		t.Fatal(e)
	}
	discardPrivateClone(parent, private)
	if _, e = os.Stat(tmp); !os.IsNotExist(e) {
		t.Fatal("private directory not retired", e)
	}
	if got, e := os.ReadFile(filepath.Join(target, "facts.md")); e != nil || string(got) != "preserve" {
		t.Fatal("target changed", e)
	}
	// A stale private handle must not delete a replacement directory.
	tmp, e = os.MkdirTemp(parentPath, ".dot-init-")
	if e != nil {
		t.Fatal(e)
	}
	prior, e := openLocalRoot(tmp)
	if e != nil {
		t.Fatal(e)
	}
	defer prior.Close()
	moved := tmp + "-moved"
	if e = os.Rename(tmp, moved); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(tmp, 0700); e != nil {
		t.Fatal(e)
	}
	discardPrivateClone(parent, prior)
	for _, p := range []string{tmp, moved} {
		if _, e = os.Stat(p); e != nil {
			t.Fatal("wrong directory removed", p, e)
		}
	}
}
