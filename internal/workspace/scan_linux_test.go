//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

func baselineFile(s string) store.File {
	b := []byte(s)
	return store.File{Entry: history.Entry{Content: history.Content{Digest: sha256.Sum256(b), Length: uint64(len(b))}}, Bytes: b}
}

func TestScanTrackedAndExpansion(t *testing.T) {
	dir, r := fixtureRoot(t)
	base := map[string]store.File{
		".dotignore":    baselineFile("cache/\n*.tmp\n"),
		"cache/tracked": baselineFile("old"),
		"deleted":       baselineFile("gone"),
	}
	if err := os.Mkdir(filepath.Join(dir, "cache"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{".dotignore": "*.tmp\n", "cache/tracked": "new", "cache/exposed": "x", "carry": "y", "later": "z", "skip.tmp": "ignore"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.Scan(context.Background(), base, []string{"carry"}, []byte("later\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Expansion, []string{"cache/exposed", "carry", "later"}) {
		t.Fatal(got.Expansion)
	}
	want := []ScanChange{{".dotignore", 2}, {"cache/exposed", 1}, {"cache/tracked", 2}, {"carry", 1}, {"deleted", 3}, {"later", 1}}
	if !reflect.DeepEqual(got.Changes, want) {
		t.Fatal(got.Changes)
	}
	if err := os.WriteFile(filepath.Join(dir, ".dotignore"), []byte("cache/\n*.tmp\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = r.Scan(context.Background(), base, nil, nil)
	if err != nil || string(got.Files["cache/tracked"]) != "new" {
		t.Fatal(got, err)
	}
	if _, ok := got.Files["cache/exposed"]; ok {
		t.Fatal("ignored untracked file included")
	}
	if err := os.Remove(filepath.Join(dir, "cache/tracked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("exposed", filepath.Join(dir, "cache/tracked")); err != nil {
		t.Fatal(err)
	}
	if got, err = r.Scan(context.Background(), base, nil, nil); err == nil || got != nil {
		t.Fatal("tracked symlink treated as deletion", got, err)
	}
}

func TestGitImportChecksBeforePublication(t *testing.T) {
	ctx := context.Background()
	dir, r := fixtureRoot(t)
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	empty := map[string]store.File{}
	blocked := func() {
		t.Helper()
		if s, err := r.scanForImport(ctx, empty, nil, nil); err != ErrGitImport || s != nil {
			t.Fatal(s, err)
		}
	}
	write(".gitignore", "*.key\n")
	write("private.key", "private")
	blocked()
	write(".dotignore", "**/*.key\n")
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	write(".git/config", "private config")
	blocked()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	write("sub/.git", "gitdir: elsewhere")
	write(".dotignore", "**/*.key\n**/.git/\n")
	blocked()
	write(".dotignore", "**/*.key\n**/.git/\n**/.git\n")
	write("sub/secret.key", "private")
	write("sub/report", "public")
	s, err := r.scanForImport(ctx, empty, nil, nil)
	if err != nil || !s.GitRules || len(s.Files) != 3 || string(s.Files["sub/report"]) != "public" {
		t.Fatal(s, err)
	}
	// A new exclusion never converts a previously tracked file into a delete.
	s, err = r.scanForImport(ctx, map[string]store.File{".git/config": baselineFile("private config")}, nil, nil)
	if err != nil || string(s.Files[".git/config"]) != "private config" {
		t.Fatal(s, err)
	}
}
