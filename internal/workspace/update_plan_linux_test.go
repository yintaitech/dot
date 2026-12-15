//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

func updateFile(n byte, data string) store.File {
	a, _ := history.ParseUUID(testUUID(n))
	v, _ := history.ParseUUID(testUUID(n + 100))
	b := []byte(data)
	return store.File{Entry: history.Entry{Asset: a, Version: v, Content: history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}}, Bytes: b}
}

func writeUpdateFixture(t *testing.T, root *Root, path, data string) {
	t.Helper()
	p := filepath.Join(root.path, path)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestUpdatePlanExpansionAndCollision(t *testing.T) {
	_, live := fixtureRoot(t)
	writeUpdateFixture(t, live, ".dotignore", "cache/\n")
	writeUpdateFixture(t, live, "cache/private", "preserve")
	writeUpdateFixture(t, live, "old", "original")
	base := map[string]store.File{
		".dotignore": updateFile(1, "cache/\n"),
		"old":        updateFile(2, "original"),
	}
	target := map[string]store.File{"new": updateFile(3, "target")}
	ctx := context.Background()
	plan, err := planUpdate(ctx, live, base, target, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.Carry, []string{"cache/private"}) || len(plan.Visible) != 1 || plan.Visible[0].Path != "cache/private" {
		t.Fatal(plan)
	}
	target["cache/private"] = updateFile(4, "preserve")
	if _, err := planUpdate(ctx, live, base, target, nil, nil); err == nil {
		t.Fatal("ignored same-byte collision accepted")
	}
	got, err := os.ReadFile(filepath.Join(live.path, "cache/private"))
	if err != nil || string(got) != "preserve" {
		t.Fatal("ignored bytes modified", err)
	}
}

func TestUpdatePlanDirectoryConversion(t *testing.T) {
	_, live := fixtureRoot(t)
	writeUpdateFixture(t, live, ".dotignore", "**/*.tmp\n")
	writeUpdateFixture(t, live, "tree/sub/file", "old")
	base := map[string]store.File{
		".dotignore":    updateFile(1, "**/*.tmp\n"),
		"tree/sub/file": updateFile(2, "old"),
	}
	target := map[string]store.File{
		".dotignore": base[".dotignore"],
		"tree":       updateFile(3, "new"),
	}
	ctx := context.Background()
	plan, err := planUpdate(ctx, live, base, target, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{}
	for _, a := range plan.Actions {
		paths = append(paths, a.Kind+":"+a.Path)
	}
	want := []string{"DELETE:tree/sub/file", "RMDIR:tree/sub", "RMDIR:tree", "INSTALL:tree"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatal(paths)
	}
	writeUpdateFixture(t, live, "tree/sub/keep.tmp", "ignored")
	if _, err := planUpdate(ctx, live, base, target, nil, nil); err == nil {
		t.Fatal("destructive conversion of ignored data accepted")
	}
}
