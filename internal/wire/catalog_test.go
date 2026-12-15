package wire

import (
	"bytes"
	"testing"
)

func TestCatalogCompleteAndScope(t *testing.T) {
	q := CatalogRequest{Operation: "strand_list", AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222", RepositoryID: "00000000-0000-4000-8000-000000000001"}
	row := CatalogStrand{RepositoryID: q.RepositoryID, RepositoryName: "repo", StrandID: "00000000-0000-4000-8000-000000000002",
		Name: "strand", RevisionID: "00000000-0000-4000-8000-000000000005", Sequence: "0", Role: "operator"}
	r := CatalogResult{Query: q, Strands: []CatalogStrand{row}, Grants: []CatalogGrant{}}
	var b bytes.Buffer
	send := func(f Frame) error { return WriteFrame(&b, f) }
	if err := SendCatalog(send, q, r); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Clone(b.Bytes())
	if got, err := ReceiveCatalog(bytes.NewReader(raw), q); err != nil || len(got.Strands) != 1 || got.Strands[0] != row {
		t.Fatal(got, err)
	}
	for _, bad := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), 0)} {
		if got, err := ReceiveCatalog(bytes.NewReader(bad), q); err == nil || got.Strands != nil {
			t.Fatal("partial catalog accepted")
		}
	}
	r.Strands = append(r.Strands, row)
	if err := SendCatalog(send, q, r); err == nil {
		t.Fatal("duplicate scope accepted")
	}
	r.Strands = []CatalogStrand{row}
	r.Strands[0].RepositoryID = row.StrandID
	if err := SendCatalog(send, q, r); err == nil {
		t.Fatal("wrong scope accepted")
	}
}

func TestRepositoryCatalogRoleGrammar(t *testing.T) {
	q := CatalogRequest{Operation: "admin_grant", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", RepositoryID: "00000000-0000-4000-8000-000000000001", PrincipalID: "00000000-0000-4000-8000-000000000003", Role: "operator"}
	var b bytes.Buffer
	if e := WriteCatalogRequest(&b, q); e != nil {
		t.Fatal(e)
	}
	for _, role := range []string{"read", "write", "unknown", ""} {
		bad := q
		bad.Role = role
		b.Reset()
		if e := WriteCatalogRequest(&b, bad); e == nil || b.Len() != 0 {
			t.Fatal("legacy/invalid grant accepted", role, e)
		}
	}
	bad := q
	bad.StrandID = "00000000-0000-4000-8000-000000000002"
	b.Reset()
	if e := WriteCatalogRequest(&b, bad); e == nil || b.Len() != 0 {
		t.Fatal("strand grant accepted", e)
	}
	list := q
	list.Operation = "admin_list"
	list.PrincipalID = ""
	list.Role = ""
	result := CatalogResult{Query: list, Strands: []CatalogStrand{}, Grants: []CatalogGrant{{PrincipalID: q.PrincipalID, Role: "operator", Source: "repository"}}}
	send := func(f Frame) error { return WriteFrame(&b, f) }
	b.Reset()
	if e := SendCatalog(send, list, result); e != nil {
		t.Fatal(e)
	}
	if _, e := ReceiveCatalog(bytes.NewReader(b.Bytes()), list); e != nil {
		t.Fatal(e)
	}
	result.Grants[0].Source = "strand"
	b.Reset()
	if e := SendCatalog(send, list, result); e == nil {
		t.Fatal("strand grant result accepted")
	}
}
