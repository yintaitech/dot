package wire

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestSuccessionStrictChainAndRecoveryBinding(t *testing.T) {
	a := "11111111-1111-4111-8111-111111111111"
	x := "22222222-2222-4222-8222-222222222222"
	y := "33333333-3333-4333-8333-333333333333"
	z := "44444444-4444-4444-8444-444444444444"
	old := "v1:" + a + ":" + x + ":" + strings.Repeat("a", 64)
	mid := "v1:" + a + ":" + y + ":" + strings.Repeat("b", 64)
	now := "v1:" + a + ":" + z + ":" + strings.Repeat("c", 64)
	edge := func(from, to string) SuccessionEdge {
		return SuccessionEdge{Predecessor: from, Successor: to, Host: "example.invalid", Port: "22",
			User: "dot", Evidence: "operator-record-1", Approved: true, Fenced: true, Verified: true}
	}
	chain := Succession{Authority: a, Records: []SuccessionEdge{edge(old, mid), edge(mid, now)}}
	raw, _ := json.Marshal(chain)
	parsed, err := ParseSuccession(raw)
	if err != nil || !parsed.Allows(old, now) || !parsed.Allows(mid, now) || parsed.Allows(now, mid) ||
		parsed.Allows(old, mid) || parsed.Allows(strings.Replace(old, a, y, 1), now) {
		t.Fatal("chain invalid", err)
	}
	for _, mutate := range []func(*Succession){
		func(s *Succession) { s.Records[1].Predecessor = old },
		func(s *Succession) { s.Records[1].Successor = old },
		func(s *Succession) { s.Records[1].Successor = "v1:" + a + ":" + z + ":" + strings.Repeat("a", 64) },
		func(s *Succession) { s.Records[1].Successor = strings.Replace(now, a, y, 1) },
		func(s *Succession) { s.Records[0].Evidence = "" },
		func(s *Succession) { s.Records[0].Approved = false },
		func(s *Succession) { s.Records[0].Fenced = false },
		func(s *Succession) { s.Records[0].Verified = false },
	} {
		bad := Succession{Authority: a, Records: append([]SuccessionEdge(nil), chain.Records...)}
		mutate(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := ParseSuccession(raw); err == nil {
			t.Fatal("invalid succession admitted")
		}
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"approved":true`, `"approved":true,"approved":true`, 1),
		strings.Replace(string(raw), `"verified":true`, `"verified":null`, 1),
		string(raw) + "{}",
	} {
		if _, err := ParseSuccession([]byte(bad)); err == nil {
			t.Fatal("malformed succession admitted")
		}
	}
	q := RecoveryRequest{Operation: "resolve", AuthorityID: a, ActivationID: z, Original: old,
		Repository: "00000000-0000-4000-8000-000000000001", Strand: "00000000-0000-4000-8000-000000000002",
		Owner: "00000000-0000-4000-8000-000000000003", Request: "00000000-0000-4000-8000-000000000099"}
	id := Identity{AuthorityID: a, ActivationID: z, PrincipalID: q.Owner}
	var b bytes.Buffer
	if err := WriteRecoveryRequest(&b, q); err != nil {
		t.Fatal(err)
	}
	control := bytes.Clone(b.Bytes())
	if _, err := ReadRecoveryRequest(bytes.NewReader(control), id, now); err == nil {
		t.Fatal("client assertion alone accepted")
	}
	if got, err := ReadRecoveryRequest(bytes.NewReader(control), id, now, parsed.Predecessors(now)...); err != nil || got != q {
		t.Fatal(got, err)
	}
	b.Reset()
	e := RecoveryEnd{RecoveryRequest: q, Serving: now, Status: "NOT_ACCEPTED", Reason: "RESOLVED"}
	if err := WriteRecoveryEnd(func(f Frame) error { return WriteFrame(&b, f) }, e); err != nil {
		t.Fatal(err)
	}
	end := bytes.Clone(b.Bytes())
	if _, err := ReadRecoveryEnd(bytes.NewReader(end), q); err == nil {
		t.Fatal("unverified successor END accepted")
	}
	if got, err := ReadRecoveryEnd(bytes.NewReader(end), q, now); err != nil || got.Serving != now || got.Original != old {
		t.Fatal(got, err)
	}
	if _, err := ReadRecoveryEnd(bytes.NewReader(end), q, mid); err == nil {
		t.Fatal("wrong active binding accepted")
	}
}
