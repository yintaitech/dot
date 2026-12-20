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

func TestARMPrincipalWireAndExactCompatibility(t *testing.T) {
	id := Identity{AuthorityID: armA, ActivationID: armB, PrincipalID: armC}
	q := ARMRequest{Operation: "arm_principal_list", AuthorityID: armA, ActivationID: armB, Limit: "1", After: armA}
	r := ARMResult{Query: q, Status: "OK", Items: []ARMItem{}, PrincipalPage: &ARMPrincipalPage{
		Principals: []ARMPrincipal{{PrincipalID: armB, Name: "Customer"}},
		NextAfter:  armB,
	}}
	if !r.valid(q, id) {
		t.Fatal("valid principal page refused")
	}
	r.PrincipalPage.NextAfter = armC
	if r.valid(q, id) {
		t.Fatal("wrong cursor accepted")
	}
	r.PrincipalPage.NextAfter = armB
	r.PrincipalPage.Principals[0].PrincipalID = armA
	if r.valid(q, id) {
		t.Fatal("nonexclusive cursor accepted")
	}
	r.PrincipalPage.Principals[0].PrincipalID = armB
	r.Status = "DENIED_OR_UNAVAILABLE"
	if r.valid(q, id) {
		t.Fatal("refusal disclosed principal data")
	}
	for _, l := range []string{"00", "-1", "+1", "4097"} {
		q.Limit = l
		if q.Valid() {
			t.Fatalf("accepted invalid limit %q", l)
		}
	}
	for _, p := range []bool{false, true} {
		for _, k := range []bool{false, true} {
			if !validARMCapabilities("management", ARMFeatureCapabilities("management", p, k)) {
				t.Fatal("known exact capability set refused")
			}
		}
	}
	if validARMCapabilities("ordinary", ARMFeatureCapabilities("management", true, false)) ||
		validARMCapabilities("management", []string{"namespace_management", "principal_management", "repository_inventory", "unknown"}) {
		t.Fatal("misplaced or unknown capability accepted")
	}
	var b bytes.Buffer
	base := ARMRequest{Operation: "arm_status", AuthorityID: armA, ActivationID: armB}
	if err := WriteARMRequest(&b, base); err != nil {
		t.Fatal(err)
	}
	f, err := ReadFrame(&b)
	if err != nil || string(f.Payload) != `{"operation":"arm_status","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","name":"","admin":""}` {
		t.Fatalf("B request bytes changed: %s %v", f.Payload, err)
	}
}

func TestARMHistoricalEmptyPrincipalReadOnly(t *testing.T) {
	id := Identity{AuthorityID: armA, ActivationID: armB, PrincipalID: armC}
	q := ARMRequest{Operation: "arm_principal_list", AuthorityID: armA, ActivationID: armB, Limit: "1", After: armA}
	r := ARMResult{Query: q, Status: "OK", Items: []ARMItem{}, PrincipalPage: &ARMPrincipalPage{
		Principals: []ARMPrincipal{{PrincipalID: armB, Name: ""}}, NextAfter: armB,
	}}
	if !r.valid(q, id) {
		t.Fatal("an older empty display label made this page unusable")
	}
	q.Operation, q.Limit, q.After = "arm_principal_create", "", ""
	r.Query = q
	r.PrincipalPage.NextAfter = ""
	if q.Valid() || r.valid(q, id) {
		t.Fatal("accepted new Principal with empty display label")
	}
}

func TestRetirementOptInAndAuditShape(t *testing.T) {
	id := Identity{AuthorityID: armA, ActivationID: armB, PrincipalID: armC}
	q := ARMRequest{Operation: "arm_status", AuthorityID: armA, ActivationID: armB}
	r := ARMResult{Query: q, Status: "OK", Items: []ARMItem{}, Remote: &ARMStatus{
		AuthorityID: armA, ActivationID: armB, PrincipalID: armC, Lane: "management", Database: "AVAILABLE", Protocol: "1",
		Capabilities: ARMRetirementCapabilities("management", true, false, true),
	}}
	if r.valid(q, id) {
		t.Fatal("legacy status exposed an unrequested capability")
	}
	q.FeatureSet = ARMRetirementCapability
	r.Query = q
	if !q.Valid() || !r.valid(q, id) {
		t.Fatal("negotiated retirement capability rejected")
	}
	q.Operation = "arm_principal_list_retired"
	if q.Valid() {
		t.Fatal("status extension accepted on inventory")
	}
	q.FeatureSet = ""
	r = ARMResult{Query: q, Status: "OK", Items: []ARMItem{}, PrincipalPage: &ARMPrincipalPage{
		Principals: []ARMPrincipal{{PrincipalID: armA, Name: "archived", RetiredAt: "2026-12-18T02:00:00Z", RetiredBy: armC}},
	}}
	if !r.valid(q, id) {
		t.Fatal("canonical retired row rejected")
	}
	q.Operation = "arm_principal_list"
	r.Query = q
	if r.valid(q, id) {
		t.Fatal("retirement provenance escaped to the active directory")
	}
	q.Operation = "arm_principal_list_retired"
	r.Query = q
	r.PrincipalPage.Principals[0].RetiredBy = armA
	if r.valid(q, id) {
		t.Fatal("impossible retirement actor accepted")
	}
}

func TestCatalogMetadataCapabilityOptIn(t *testing.T) {
	id := Identity{AuthorityID: armA, ActivationID: armB, PrincipalID: armC}
	q := ARMRequest{Operation: "arm_status", AuthorityID: armA, ActivationID: armB}
	r := ARMResult{Query: q, Status: "OK", Items: []ARMItem{}, Remote: &ARMStatus{
		AuthorityID: armA, ActivationID: armB, PrincipalID: armC, Lane: "ordinary", Database: "AVAILABLE", Protocol: "1",
		Capabilities: ARMCatalogMetadataCapabilities(),
	}}
	if r.valid(q, id) {
		t.Fatal("unsolicited capability breaks legacy status")
	}
	q.FeatureSet = CatalogMetadataFeature
	r.Query = q
	if !q.Valid() || !r.valid(q, id) {
		t.Fatal("explicit ordinary feature rejected")
	}
	r.Remote.Lane = "management"
	if r.valid(q, id) {
		t.Fatal("ordinary capability advertised on management lane")
	}
	q.Operation = "arm_repository_list"
	if q.Valid() {
		t.Fatal("feature discovery accepted on inventory")
	}
}
