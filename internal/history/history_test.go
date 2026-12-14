package history

import (
	"encoding/hex"
	"errors"
	"github.com/yintaitech/dot/internal/binding"
	"testing"
)

func id(n byte) UUID { var u UUID; u[6] = 0x40; u[8] = 0x80; u[15] = n; return u }
func digest(t *testing.T, s string) binding.Digest {
	t.Helper()
	b, e := hex.DecodeString(s)
	if e != nil || len(b) != 32 {
		t.Fatal("bad fixture")
	}
	var d binding.Digest
	copy(d[:], b)
	return d
}
func TestFrozenCommitments(t *testing.T) {
	scope := Scope{id(1), id(2)}
	g := Revision{ID: id(5), Digest: digest(t, "600eec6d85ba38cbbc420997f2f22f2e9f8330c5f06021dd36b74c7321360578")}
	content := Content{binding.Hash([]byte("hello\n")), 6}
	r := Revision{ID: id(6), Sequence: 1, Count: 1, Digest: digest(t, "4ca9aa684cbebaf90d87bc45fed1b59457d669ce66f6311e7bfb01bf69ae0889"), Transaction: &Transaction{ID: id(7), Owner: id(3), Request: id(4), Input: digest(t, "d1b45f641c3f504d14328c56f298d2746c2fd702f5afbdbc82e8924aece9ebe4"), Metadata: binding.Metadata([]byte("修改"), nil)}}
	v := NewVerifier(scope)
	if e := v.Add(g, nil); e != nil {
		t.Fatal(e)
	}
	x := Transition{Asset: id(8), Version: id(9), Path: "facts.md", Created: 1, Content: &content}
	if e := v.Add(r, []Transition{x}); e != nil {
		t.Fatal(e)
	}
	live, e := v.Snapshot(r.ID, 1)
	if e != nil || len(live) != 1 || live["facts.md"].Asset != id(8) {
		t.Fatalf("snapshot: %v %v", live, e)
	}
	// Equal-count substitution is not caught by a count-only checker.
	broken := NewVerifier(scope)
	if e = broken.Add(g, nil); e != nil {
		t.Fatal(e)
	}
	x.Path = "other.md"
	if e = broken.Add(r, []Transition{x}); !errors.Is(e, ErrIntegrity) {
		t.Fatalf("expected digest failure: %v", e)
	}
	if _, e = broken.Snapshot(r.ID, 1); e == nil {
		t.Fatal("poisoned history disclosed")
	}
}
func TestContentAndDiff(t *testing.T) {
	c := Content{binding.Hash([]byte("x")), 1}
	if e := CheckContent(c, []byte("x")); e != nil {
		t.Fatal(e)
	}
	if e := CheckContent(c, []byte("y")); !errors.Is(e, ErrIntegrity) {
		t.Fatal("same-length corruption accepted")
	}
	a := map[string]Entry{"a": {id(1), id(2), c}}
	b := map[string]Entry{"a": {id(3), id(4), c}}
	d := Diff(a, b)
	if len(d) != 2 || d[0].Operation != 3 || d[1].Operation != 1 {
		t.Fatal(d)
	}
}
func TestManifest(t *testing.T) {
	c := Content{binding.Hash(nil), 0}
	if e := ValidateManifest(map[string]Entry{"a": {Content: c}, "a/b": {Content: c}}); e == nil {
		t.Fatal("ancestor conflict")
	}
	if e := ValidateManifest(map[string]Entry{".dotignore/x": {Content: c}}); e == nil {
		t.Fatal("reserved descendant")
	}
	if e := ValidateManifest(map[string]Entry{"a/b": {Content: c}, "a/c": {Content: c}}); e != nil {
		t.Fatal(e)
	}
}
