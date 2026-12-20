package wire

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/history"
)

func TestCatalogCompleteAndScope(t *testing.T) {
	q := CatalogRequest{Operation: "strand_list", AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222", RepositoryID: "00000000-0000-4000-8000-000000000001"}
	row := CatalogStrand{RepositoryID: q.RepositoryID, RepositoryName: "fixture/repo", StrandID: "00000000-0000-4000-8000-000000000002",
		Name: "strand", RevisionID: "00000000-0000-4000-8000-000000000005", Sequence: "0", Role: "operator"}
	r := CatalogResult{Query: q, Strands: []CatalogStrand{row}, Grants: []CatalogGrant{}}
	var b bytes.Buffer
	send := func(f Frame) error { return WriteFrame(&b, f) }
	if err := SendCatalog(send, q, r); err != nil {
		t.Fatal(err)
	}
	rowJSON, err := json.Marshal(row)
	if err != nil || bytes.Contains(rowJSON, []byte(`"commitment"`)) || bytes.Contains(rowJSON, []byte(`"committed_at"`)) || bytes.Contains(rowJSON, []byte(`"message"`)) {
		t.Fatal("legacy strand list row shape changed", string(rowJSON), err)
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

func TestCompleteRepositoryCatalog(t *testing.T) {
	q := CatalogRequest{Operation: "repository_catalog", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", Name: "fixture/customers"}
	repo := "00000000-0000-4000-8000-000000000001"
	r := CatalogResult{Query: q, Repository: &CatalogRepository{RepositoryID: repo, Name: q.Name, Role: "operator"}, Strands: []CatalogStrand{}, Grants: []CatalogGrant{}}
	check := func(r CatalogResult, want bool) {
		t.Helper()
		var b bytes.Buffer
		err := SendCatalog(func(f Frame) error { return WriteFrame(&b, f) }, q, r)
		if (err == nil) != want {
			t.Fatal(err, want)
		}
		if want {
			got, e := ReceiveCatalog(bytes.NewReader(b.Bytes()), q)
			if e != nil || got.Repository == nil || got.Repository.RepositoryID != repo || len(got.Strands) != len(r.Strands) {
				t.Fatal(got, e)
			}
		}
	}
	check(r, true) // empty repo retains exact identity
	r.Strands = []CatalogStrand{{RepositoryID: repo, RepositoryName: q.Name, StrandID: "00000000-0000-4000-8000-000000000002", Name: "same", RevisionID: "00000000-0000-4000-8000-000000000005", Sequence: "0", Role: "operator", Commitment: strings.Repeat("a", 64), CommittedAt: "2026-01-02T03:04:05Z"}}
	check(r, true)
	complete := r.Strands[0]
	r.Strands[0].Commitment = ""
	check(r, false) // partial metadata is not a legacy row
	r.Strands[0].CommittedAt = ""
	check(r, true) // older authorities remain readable
	r.Strands[0] = complete
	r.Strands[0].Message = "unexpected genesis message"
	check(r, false)
	r.Strands[0] = complete
	r.Strands[0].RepositoryID = r.Strands[0].StrandID
	check(r, false)
	r.Strands[0].RepositoryID = repo
	r.Strands[0].Role = "admin"
	check(r, false)
	r.Strands[0].Role = "operator"
	r.Repository = nil
	check(r, false)
}

func TestRepositoryCatalogStreamCanonical(t *testing.T) {
	q := CatalogRequest{Operation: "repository_catalog", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", RepositoryID: "00000000-0000-4000-8000-000000000001"}
	r := CatalogResult{Query: q, Repository: &CatalogRepository{RepositoryID: q.RepositoryID, Name: "fixture/客户 <&>", Role: "operator"}, Strands: []CatalogStrand{{RepositoryID: q.RepositoryID, RepositoryName: "fixture/客户 <&>", StrandID: "00000000-0000-4000-8000-000000000002", Name: "名称 <&>", RevisionID: "00000000-0000-4000-8000-000000000005", Sequence: "1", Role: "operator", Commitment: strings.Repeat("b", 64), Message: "initial commit", CommittedAt: "2026-01-02T03:04:05Z"}}, Grants: []CatalogGrant{}}
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(CatalogEncoding(r))
	if e != nil || !bytes.Equal(raw, got) {
		t.Fatal(string(raw), string(got), e)
	}
	spec, e := RepositoryCatalogSpec(r)
	if e != nil {
		t.Fatal(e)
	}
	decoded, e := DecodeRepositoryCatalog(bytes.NewReader(raw), q, spec)
	if e != nil || decoded.Strands[0] != r.Strands[0] {
		t.Fatal(decoded, e)
	}
	for _, bad := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), ' '), bytes.Replace(raw, []byte(`"sequence":"1"`), []byte(`"sequence":"1","sequence":"1"`), 1)} {
		if _, e = DecodeRepositoryCatalog(bytes.NewReader(bad), q, SnapshotSpec("catalog_result", bad)); e == nil {
			t.Fatal("invalid canonical catalog accepted")
		}
	}
	if catalogRowLimit(q) != 200000 || catalogRowLimit(CatalogRequest{Operation: "strand_list"}) != 100000 {
		t.Fatal("independent bounds")
	}
}

func TestCatalogLabelByteBoundary(t *testing.T) {
	q := CatalogRequest{Operation: "strand_create", AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", RepositoryID: "00000000-0000-4000-8000-000000000001"}
	id := Identity{AuthorityID: q.AuthorityID, ActivationID: q.ActivationID, PrincipalID: "00000000-0000-4000-8000-000000000003"}
	for _, tc := range []struct {
		name  string
		valid bool
	}{
		{strings.Repeat("a", 255), true}, {strings.Repeat("é", 127) + "a", true}, {strings.Repeat("é", 128), false}, {".dot", false}, {"a/b", false}, {"", false}, {"invalid\x00", false},
	} {
		name := tc.name
		if history.ValidStrandName(name) != tc.valid {
			t.Fatal("label contract", len(name))
		}
		q.Name = name
		var b bytes.Buffer
		e := WriteCatalogRequest(&b, q)
		if tc.valid {
			got, e2 := ReadCatalogRequest(&b, id)
			if e != nil || e2 != nil || got != q {
				t.Fatal("valid label", len(name), e, e2)
			}
		} else {
			if e == nil || b.Len() != 0 {
				t.Fatal("invalid label emitted", len(name))
			}
			raw, _ := json.Marshal(q)
			if e = WriteFrame(&b, Frame{Type: Control, Payload: raw}); e != nil {
				t.Fatal(e)
			}
			if _, e = ReadCatalogRequest(&b, id); e == nil {
				t.Fatal("invalid label read", len(name))
			}
		}
	}
}
