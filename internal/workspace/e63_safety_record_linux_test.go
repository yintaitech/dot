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
	"github.com/yintaitech/dot/internal/store"
)

// '<' consumes one legal path byte but six serialized JSON bytes.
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
			ctx := context.Background()
			livePath, live := fixtureRoot(t)
			statePath, protected := fixtureRoot(t)
			s, _ := readyFixture(livePath, live.id)
			// Seed only a verified Base, with no Carry, as a previous accepted
			// .dotignore would look. Remove that rule in the live tree; real
			// Freeze now discovers each formerly ignored addition as a warning.
			rule := "**\n"
			base := map[string]store.File{".dotignore": updateFile(81, rule)}
			repo, _ := history.ParseUUID(s.Repository)
			strand, _ := history.ParseUUID(s.Strand)
			pin, _ := history.ParseUUID(s.Base.Revision)
			bd, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 1, map[string]history.Entry{".dotignore": base[".dotignore"].Entry})
			if err != nil {
				t.Fatal(err)
			}
			ref, manifest, err := prepareBase(s, pin, 1, bd, base)
			if err != nil {
				t.Fatal(err)
			}
			s.Base = ref
			gen := filepath.Join(statePath, "generations", ref.Generation.ID)
			for _, dir := range []string{filepath.Join(gen, "files"), filepath.Join(statePath, "packages")} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := encodeState(s)
			if err != nil {
				t.Fatal(err)
			}
			record, err := encodeRecord(raw)
			if err != nil {
				t.Fatal(err)
			}
			for path, content := range map[string][]byte{
				filepath.Join(statePath, "lock"):          nil,
				filepath.Join(statePath, "state"):         record,
				filepath.Join(gen, "manifest"):            manifest,
				filepath.Join(gen, "files", ".dotignore"): []byte(rule),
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

			write := func(p, data string) {
				t.Helper()
				if err := history.ValidatePath(p); err != nil {
					t.Fatal(err)
				}
				writeUpdateFixture(t, live, p, data)
			}
			wantCarry := []string{}
			for batch := 0; batch < 2; batch++ {
				paths := []string{}
				for i := 0; i < 700; i++ {
					p := e63EscapePath(fmt.Sprintf("p%05d", batch*700+i), 5300)
					write(p, "x")
					paths = append(paths, p)
				}
				v, err := localFreeze(ctx, d, live, s.Workspace)
				if err != nil || v == nil || !sameJSON(v.Package.CarryBefore, wantCarry) || !sameJSON(v.Package.Expansion, paths) {
					t.Fatal("real prior Freeze failed to record the exact ignore expansion", err)
				}
				wantCarry = append(wantCarry, paths...)
				for _, p := range paths {
					// Remove only the unique first component of this fixture's
					// own path. Durable Carry is not manually changed.
					if err := os.RemoveAll(filepath.Join(livePath, strings.SplitN(p, "/", 2)[0])); err != nil {
						t.Fatal(err)
					}
				}
			}
			raw, err = d.ReadRecord()
			if err != nil {
				t.Fatal(err)
			}
			s, err = decodeState(raw)
			if err != nil || !sameJSON(s.Carry, wantCarry) || s.Package == nil {
				t.Fatal("Carry was not published by the two real prior freezes", err)
			}
			previous, err := os.ReadFile(filepath.Join(statePath, "packages", s.Package.ID, "manifest"))
			if err != nil {
				t.Fatal(err)
			}

			encoded := func(v any) int {
				t.Helper()
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return len(b)
			}
			makeItem := func(p, data string) manifestItem {
				return manifestItem{Path: p, Length: fmt.Sprint(len(data)), Digest: digestText([]byte(data))}
			}
			// Independent length oracle. Asset digest and Request ID widths
			// are fixed. Each newly exposed path occurs in both candidate and W.
			model := frozenPackage{
				Version: 1, Binding: 2, Workspace: s.Workspace, Repository: s.Repository, Strand: s.Strand,
				Owner: s.Principal, Request: testUUID(23), Authority: s.Authority, Profile: s.Profile,
				Base: *s.Base, Asset: strings.Repeat("0", 64), Candidate: []manifestItem{makeItem("facts.md", "x")},
				CarryBefore: wantCarry, Expansion: []string{"facts.md"},
			}
			used := encoded(model)
			for i := 0; ; i++ {
				p := e63EscapePath(fmt.Sprintf("q%05d", i), 5300)
				item := makeItem(p, "x")
				cost := encoded(item) + encoded(p) + 2
				if used+cost+150 > limit+excess {
					break
				}
				used += cost
				model.Candidate = append(model.Candidate, item)
				model.Expansion = append(model.Expansion, p)
			}
			left := limit + excess - used - encoded("z/a/a/a") - encoded(makeItem("z/a/a/a", "x")) - 2
			facts := "x"
			if left%2 != 0 {
				facts = "0123456789"
				model.Candidate[0] = makeItem("facts.md", facts)
				left--
			}
			tail := e63EscapePath("z", left/2)
			model.Candidate = append(model.Candidate, makeItem(tail, "x"))
			model.Expansion = append(model.Expansion, tail)
			if n := encoded(model); n != limit+excess || len(model.Candidate)+1 > history.MaxChanges {
				t.Fatalf("oracle size/count %d/%d, want %d", n, len(model.Candidate), limit+excess)
			}
			for _, p := range model.Expansion {
				write(p, "x")
			}
			write("facts.md", facts)

			view, err := localFreeze(ctx, d, live, s.Workspace)
			after, readErr := d.ReadRecord()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if excess == 1 {
				if !errors.Is(err, history.ErrLimit) || view != nil || !bytes.Equal(after, raw) {
					t.Fatal("oversized safety record published or changed protected state", err)
				}
				dir := filepath.Join(statePath, "packages")
				names, err := os.ReadDir(dir)
				saved, readErr := os.ReadFile(filepath.Join(dir, s.Package.ID, "manifest"))
				if err != nil || len(names) != 1 || names[0].Name() != s.Package.ID || readErr != nil || !bytes.Equal(previous, saved) {
					t.Fatal("oversized safety record changed original package", names, err, readErr)
				}
			} else {
				if err != nil || view == nil || !sameJSON(view.Package.CarryBefore, wantCarry) ||
					!sameJSON(view.Package.Expansion, model.Expansion) || !sameJSON(view.Package.Candidate, model.Candidate) {
					t.Fatal("exact allowed record truncated or rejected", err)
				}
				n, err := os.Stat(filepath.Join(statePath, "packages", view.Package.Request, "manifest"))
				if err != nil || n.Size() != int64(limit) {
					t.Fatal("published size does not match oracle", n, err)
				}
			}
			for _, item := range model.Candidate {
				b, err := os.ReadFile(filepath.Join(livePath, item.Path))
				if err != nil || digestText(b) != item.Digest {
					t.Fatal("live edit lost", err)
				}
			}
			t.Logf("E6_L10_SAFETY_RECORD encoded=%d exact_e_w=true original_live_preserved=true real_prior_freezes=2", limit+excess)
		})
	}
}
