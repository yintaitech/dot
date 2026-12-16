package wire

import (
	"bytes"
	"testing"
)

const armA = "11111111-1111-4111-8111-111111111111"
const armB = "22222222-2222-4222-8222-222222222222"
const armC = "33333333-3333-4333-8333-333333333333"

func TestARMExactWireCompletion(t *testing.T) {
	id := Identity{AuthorityID: armA, ActivationID: armB, PrincipalID: armC}
	q := ARMRequest{Operation: "arm_status", AuthorityID: armA, ActivationID: armB}
	var b bytes.Buffer
	if err := WriteARMRequest(&b, q); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadARMRequest(&b, id); err != nil || got != q {
		t.Fatalf("%+v %v", got, err)
	}
	result := ARMResult{Query: q, Status: "OK", Items: []ARMItem{}, Remote: &ARMStatus{
		AuthorityID: armA, ActivationID: armB, PrincipalID: armC, Lane: "management", Protocol: "1", Database: "AVAILABLE", Capabilities: ARMCapabilities("management")}}
	if err := SendARMResult(func(f Frame) error { return WriteFrame(&b, f) }, result, q, id); err != nil {
		t.Fatal(err)
	}
	p := append([]byte(nil), b.Bytes()...)
	if got, err := ReceiveARMResult(bytes.NewReader(p), q, id); err != nil || got.Remote == nil {
		t.Fatalf("%+v %v", got, err)
	}
	for _, mut := range [][]byte{p[:len(p)-3], append(append([]byte(nil), p...), 0)} {
		if _, err := ReceiveARMResult(bytes.NewReader(mut), q, id); err == nil {
			t.Fatal("incomplete stream admitted")
		}
	}
	bad := id
	bad.PrincipalID = armB
	if _, err := ReceiveARMResult(bytes.NewReader(p), q, bad); err == nil {
		t.Fatal("wrong principal admitted")
	}
	result.Remote.Capabilities = append(result.Remote.Capabilities, "principal_management")
	if err := SendARMResult(func(Frame) error { return nil }, result, q, id); err == nil {
		t.Fatal("unsupported scope accepted")
	}
}
func TestARMResultScopeAndMutation(t *testing.T) {
	id := Identity{AuthorityID: armA, ActivationID: armB, PrincipalID: armC}
	q := ARMRequest{Operation: "arm_repository_create", AuthorityID: armA, ActivationID: armB, Name: "ns/repo", Admin: armC}
	r := ARMResult{Query: q, Status: "OK", Items: []ARMItem{{NamespaceID: armA, NamespaceName: "ns", RepositoryID: armB, Name: q.Name, Admin: q.Admin}}}
	if !r.valid(q, id) {
		t.Fatal("valid create rejected")
	}
	r.Items[0].Admin = armB
	if r.valid(q, id) {
		t.Fatal("wrong returned admin admitted")
	}
	r.Status = "DENIED_OR_UNAVAILABLE"
	if r.valid(q, id) {
		t.Fatal("denial disclosed protected data")
	}
	r.Items = []ARMItem{}
	if !r.valid(q, id) {
		t.Fatal("verified refusal rejected")
	}
}
