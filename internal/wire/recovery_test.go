package wire

import (
	"bytes"
	"strings"
	"testing"
)

func TestRecoveryEndExactOriginalKey(t *testing.T) {
	q := RecoveryRequest{
		Operation: "result", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222",
		Repository: "00000000-0000-4000-8000-000000000001", Strand: "00000000-0000-4000-8000-000000000002",
		Owner: "00000000-0000-4000-8000-000000000003", Request: "00000000-0000-4000-8000-000000000099",
	}
	q.Original = "v1:" + q.AuthorityID + ":" + q.ActivationID + ":" + strings.Repeat("a", 64)
	id := Identity{PrincipalID: q.Owner, AuthorityID: q.AuthorityID, ActivationID: q.ActivationID}
	var b bytes.Buffer
	if err := WriteRecoveryRequest(&b, q); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadRecoveryRequest(&b, id, q.Original); err != nil || got != q {
		t.Fatal(got, err)
	}
	e := RecoveryEnd{RecoveryRequest: q, Serving: q.Original, Status: "NOT_ACCEPTED", Reason: "RESOLVED"}
	if err := WriteRecoveryEnd(func(f Frame) error { return WriteFrame(&b, f) }, e); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Clone(b.Bytes())
	if got, err := ReadRecoveryEnd(bytes.NewReader(raw), q); err != nil || got.Status != e.Status || got.Input != nil {
		t.Fatal(got, err)
	}
	other := q
	other.Request = "00000000-0000-4000-8000-000000000098"
	if _, err := ReadRecoveryEnd(bytes.NewReader(raw), other); err == nil {
		t.Fatal("other request accepted")
	}
	if _, err := ReadRecoveryEnd(bytes.NewReader(raw[:len(raw)-1]), q); err == nil {
		t.Fatal("incomplete result accepted")
	}
	if _, err := ReadRecoveryEnd(bytes.NewReader(append(raw, 0)), q); err == nil {
		t.Fatal("trailing data accepted")
	}
}
