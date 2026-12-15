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
