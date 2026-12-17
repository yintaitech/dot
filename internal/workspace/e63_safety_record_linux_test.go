//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/history"
)

// Use legally named paths with HTML-sensitive characters: a rune like '<'
// consumes one path byte but six serialized JSON bytes. A product-wide
// bound cannot assume encoded record size equals the sum of raw path bytes.
func e63EscapePath(prefix string, extra int) string {
	parts := []string{prefix, "a", "a", "a"}
	n, tail := extra/6, extra%6
	for i := range parts {
		add := min(n, 245)
		parts[i] += strings.Repeat("<", add)
		n -= add
	}
	if n != 0 {
		panic("bad independent test padding")
	}
	parts[3] += strings.Repeat("x", tail)
	return strings.Join(parts, "/")
}

func TestE63FreezeSafetyRecordEncodedBoundary(t *testing.T) {
	if os.Getenv("DOT_E6_RESOURCE_BOUNDARIES") != "1" {
		t.Skip("explicit E6 resource acceptance")
	}
	const limit = 16 * 1024 * 1024
	if history.MaxAssetBytes != limit {
		t.Fatal("L10 frozen safety record cap changed")
	}
	for _, excess := range []int{0, 1} {
		t.Run(fmt.Sprint(limit+excess), func(t *testing.T) {
			livePath, live := fixtureRoot(t)
			statePath, protected := fixtureRoot(t)
			s, manifest := readyFixture(livePath, live.id)
			gen := filepath.Join(statePath, "generations", s.Base.Generation.ID)
			for _, dir := range []string{filepath.Join(gen, "files"), filepath.Join(statePath, "packages")} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for path, content := range map[string][]byte{
				filepath.Join(statePath, "lock"):        nil,
				filepath.Join(gen, "manifest"):          manifest,
				filepath.Join(gen, "files", "facts.md"): []byte("old"),
				filepath.Join(livePath, "facts.md"):     []byte("new"),
			} {
				if err := os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
			}
			d, err := LockRecords(statePath, protected.id, true)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			ctx := context.Background()
			base, err := readBase(ctx, d, s)
			if err != nil {
				t.Fatal(err)
			}
			candidate := candidateFromScan(base, &ScanResult{Files: map[string][]byte{"facts.md": []byte("new")}})
			// Independently calculate the full production record length.
			// Runtime UUIDs and digests are variable bytes of fixed length.
			model := frozenPackage{
				Version: 1, Binding: 2, Workspace: s.Workspace, Repository: s.Repository, Strand: s.Strand,
				Owner: s.Principal, Request: testUUID(23), Authority: s.Authority, Profile: s.Profile,
				Base: *s.Base, Asset: strings.Repeat("0", 64), Candidate: frozenItems(candidate),
				CarryBefore: []string{}, Expansion: []string{},
			}
			encoded := func(value any) int {
				t.Helper()
				b, e := json.Marshal(value)
				if e != nil {
					t.Fatal(e)
				}
				return len(b)
			}
			used := encoded(model)
			// Keep up to 5,400 bytes free for one specially sized final
			// path. Fixed-width numeric prefixes make ordering canonical.
			for i := 0; ; i++ {
				p := e63EscapePath(fmt.Sprintf("p%05d", i), 5300)
				cost := encoded(p)
				if i > 0 {
					cost++
				}
				if used+cost+40 > limit+excess {
					break
				}
				used += cost
				model.CarryBefore = append(model.CarryBefore, p)
			}
			tail := e63EscapePath("z", limit+excess-used-encoded("z/a/a/a")-1)
			model.CarryBefore = append(model.CarryBefore, tail)
			if n := encoded(model); n != limit+excess {
				t.Fatalf("oracle size got %d, want %d", n, limit+excess)
			}
			if len(model.CarryBefore) >= history.MaxLiveAssets {
				t.Fatal("fixture would fail path count first")
			}
			for _, p := range model.CarryBefore {
				if e := history.ValidatePath(p); e != nil {
					t.Fatal("fixture path invalid", e)
				}
			}
			s.Carry = model.CarryBefore
			raw, err := encodeState(s)
			if err != nil {
				t.Fatal(err)
			}
			record, err := encodeRecord(raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(statePath, "state"), record, 0600); err != nil {
				t.Fatal(err)
			}
			view, err := localFreeze(ctx, d, live, s.Workspace)
			after, readErr := d.ReadRecord()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if excess == 1 {
				if !errors.Is(err, history.ErrLimit) || view != nil || !bytes.Equal(after, raw) {
					t.Fatal("oversized safety record published or changed protected state", err)
				}
				names, err := os.ReadDir(filepath.Join(statePath, "packages"))
				if err != nil || len(names) != 0 {
					t.Fatal("oversized safety record left package data", names, err)
				}
			} else {
				if err != nil || view == nil || !sameJSON(view.Package.CarryBefore, model.CarryBefore) {
					t.Fatal("exact allowed record truncated or rejected", err)
				}
				n, err := os.Stat(filepath.Join(statePath, "packages", view.Package.Request, "manifest"))
				if err != nil || n.Size() != int64(limit) {
					t.Fatal("published size does not match oracle", n, err)
				}
			}
			preserved, err := os.ReadFile(filepath.Join(livePath, "facts.md"))
			if err != nil || string(preserved) != "new" {
				t.Fatal("live edit lost", err)
			}
			t.Logf("E6_L10_SAFETY_RECORD encoded=%d exact_e_w=true original_live_preserved=true", limit+excess)
		})
	}
}
