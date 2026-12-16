package wire

import (
	"bytes"
	"testing"
)

func TestScopeLocatorExactEnd(t *testing.T) {
	id := Identity{AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "00000000-0000-4000-8000-000000000003"}
	q := ScopeRequest{AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, Repository: "fixture/客户", Strand: "Case A"}
	var b bytes.Buffer
	if err := WriteScopeRequest(&b, q); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadScopeRequest(&b, id); err != nil || got != q {
		t.Fatal(got, err)
	}
	s := ScopeSelection{RepositoryID: "00000000-0000-4000-8000-000000000001", StrandID: "00000000-0000-4000-8000-000000000002"}
	if err := WriteScopeEnd(func(f Frame) error { return WriteFrame(&b, f) }, q, s); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Clone(b.Bytes())
	if got, err := ReadScopeEnd(bytes.NewReader(raw), q); err != nil || got != s {
		t.Fatal(got, err)
	}
	q.Strand = "case A"
	if got, err := ReadScopeEnd(bytes.NewReader(raw), q); err == nil || got != (ScopeSelection{}) {
		t.Fatal("wrong exact label accepted")
	}
	for _, bad := range []string{"", ".", "..", "a/b", "a:b", "a\\b", "a\n"} {
		if ValidLocatorLabel(bad) {
			t.Fatal("invalid label", bad)
		}
	}
}
