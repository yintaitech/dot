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
