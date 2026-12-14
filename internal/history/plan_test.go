package history

import (
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
)

func allocator() func() (UUID, error) {
	n := uint64(100)
	return func() (UUID, error) {
		n++
		var id UUID
		binary.BigEndian.PutUint64(id[8:], n)
		id[6] = 0x40
		id[8] = 0x80
		return id, nil
	}
}
func TestPlanNetChanges(t *testing.T) {
	a, b := Content{binding.Hash([]byte("a")), 1}, Content{binding.Hash([]byte("b")), 1}
	base := map[string]Entry{"old": {id(1), id(2), a}, "keep": {id(3), id(4), b}, "modify": {id(5), id(6), a}}
	next := map[string]Content{"keep": b, "modify": b, "new": a}
	plan, e := PlanChanges(base, next, allocator())
	if e != nil {
		t.Fatal(e)
	}
	if len(plan.Records) != 3 || plan.ChangeBytes != 2 || plan.Manifest["keep"] != base["keep"] || plan.Manifest["modify"].Asset != base["modify"].Asset || plan.Manifest["modify"].Version == base["modify"].Version || plan.Manifest["new"].Asset == base["old"].Asset {
		t.Fatal(plan)
	}
	if _, ok := plan.Manifest["old"]; ok {
		t.Fatal("deleted asset remains")
	}
	if len(base) != 3 || base["modify"].Content != a {
		t.Fatal("base mutated")
	}
	// File/directory conversion depends on final complete candidate only.
	p, e := PlanChanges(map[string]Entry{"a": base["old"]}, map[string]Content{"a/b": a}, allocator())
	if e != nil || len(p.Records) != 2 {
		t.Fatal(p, e)
	}
	d, e := BaseDigest(Scope{id(1), id(2)}, id(5), 0, map[string]Entry{})
	if e != nil || d != digest(t, "e6ab759922f1871b4be44a71559542423977fa561255591ec64c90cd1d2996db") {
		t.Fatal(d, e)
	}
}
func TestPlanL1Pairs(t *testing.T) {
	// Each test isolates one boundary; descriptors need no blob allocation.
	empty := Content{binding.Hash(nil), 0}
	candidate := map[string]Content{}
	for i := 0; i < 1000; i++ {
		candidate[fmt.Sprintf("f%d", i)] = empty
	}
	if p, e := PlanChanges(nil, candidate, allocator()); e != nil || len(p.Records) != 1000 {
		t.Fatal(len(p.Records), e)
	}
	candidate["excess"] = empty
	calls := 0
	alloc := func() (UUID, error) { calls++; return id(99), nil }
	if _, e := PlanChanges(nil, candidate, alloc); !errors.Is(e, ErrLimit) || calls != 0 {
		t.Fatal("count bound", e, calls)
	}
	big := Content{binding.Hash([]byte("descriptor-fixture")), MaxAssetBytes}
	candidate = map[string]Content{"a": big, "b": big, "c": big, "d": big}
	if p, e := PlanChanges(nil, candidate, allocator()); e != nil || p.ChangeBytes != MaxChangeBytes {
		t.Fatal(p.ChangeBytes, e)
	}
	candidate["e"] = Content{binding.Hash([]byte("e")), 1}
	if _, e := PlanChanges(nil, candidate, alloc); !errors.Is(e, ErrLimit) || calls != 0 {
		t.Fatal("byte bound", e, calls)
	}
	candidate = map[string]Content{".dotignore": {binding.Hash(nil), MaxRuleBytes}}
	if _, e := PlanChanges(nil, candidate, allocator()); e != nil {
		t.Fatal(e)
	}
	candidate[".dotignore"] = Content{binding.Hash(nil), MaxRuleBytes + 1}
	if _, e := PlanChanges(nil, candidate, alloc); !errors.Is(e, ErrLimit) || calls != 0 {
		t.Fatal("rule bound", e, calls)
	}
}
