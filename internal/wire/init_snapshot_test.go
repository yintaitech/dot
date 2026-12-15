package wire

import (
	"bytes"
	"testing"
)

func TestInitSnapshotSelector(t *testing.T) {
	id := Identity{AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "00000000-0000-4000-8000-000000000003"}
	q := SnapshotRequest{
		AuthorityID: id.AuthorityID, ActivationID: id.ActivationID,
		RepositoryID: "00000000-0000-4000-8000-000000000001", StrandID: "00000000-0000-4000-8000-000000000002", Initialize: true,
	}
	var b bytes.Buffer
	if err := WriteSnapshotRequest(&b, q); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadSnapshotRequest(&b, id); err != nil || got != q {
		t.Fatal(got, err)
	}
	q.RevisionID = "00000000-0000-4000-8000-000000000005"
	if err := WriteSnapshotRequest(&b, q); err == nil {
		t.Fatal("historical genesis selector accepted")
	}
}
