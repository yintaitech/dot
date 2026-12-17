package wire

import (
	"bytes"
	"encoding/json"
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

func TestAcceptingScopeIsExactlyOneStrand(t *testing.T) {
	q := RecoveryRequest{
		Operation: "commit", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222",
		Repository: "00000000-0000-4000-8000-000000000001", Strand: "00000000-0000-4000-8000-000000000002",
		Owner: "00000000-0000-4000-8000-000000000003", Request: "00000000-0000-4000-8000-000000000099",
	}
	q.Original = "v1:" + q.AuthorityID + ":" + q.ActivationID + ":" + strings.Repeat("a", 64)
	id := Identity{PrincipalID: q.Owner, AuthorityID: q.AuthorityID, ActivationID: q.ActivationID}
	control := func(single RecoveryRequest) {
		t.Helper()
		var b bytes.Buffer
		if err := WriteRecoveryRequest(&b, single); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadRecoveryRequest(&b, id, single.Original); err != nil || got != single {
			t.Fatalf("valid single scope got %+v, %v", got, err)
		}
	}
	control(q)
	for _, tt := range []struct{ name, repo, strand string }{
		{"same_repository", q.Repository, "00000000-0000-4000-8000-000000000004"},
		{"other_repository", "00000000-0000-4000-8000-000000000005", "00000000-0000-4000-8000-000000000006"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			second := q
			second.Repository, second.Strand = tt.repo, tt.strand
			control(second)

			// Bounded, in-memory grammar test only: even two individually
			// valid scopes cannot form one accepting request.
			literal := struct {
				RecoveryRequest
				Scopes [2]struct {
					Repository string `json:"repository_id"`
					Strand     string `json:"strand_id"`
				} `json:"scopes"`
			}{RecoveryRequest: q}
			literal.Scopes[0].Repository, literal.Scopes[0].Strand = q.Repository, q.Strand
			literal.Scopes[1].Repository, literal.Scopes[1].Strand = second.Repository, second.Strand
			payload, err := json.Marshal(literal)
			if err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			if err = WriteFrame(&b, Frame{Type: Control, Payload: payload}); err != nil {
				t.Fatal(err)
			}
			if got, err := ReadRecoveryRequest(&b, id, q.Original); err != ErrProtocol || got != (RecoveryRequest{}) {
				t.Fatalf("multi-scope input got %+v, %v, want empty request and protocol error", got, err)
			}
		})
	}
}
