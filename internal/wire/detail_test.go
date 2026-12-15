package wire

import (
	"bytes"
	"testing"

	"github.com/yintaitech/dot/internal/history"
)

func TestHistoricalVersionComparisonExactEndpoints(t *testing.T) {
	q := DetailRequest{Operation: "diff", AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		RepositoryID: "00000000-0000-4000-8000-000000000001", StrandID: "00000000-0000-4000-8000-000000000002",
		Mode: "version", First: "00000000-0000-4000-8000-000000000009", Second: "00000000-0000-4000-8000-00000000002c"}
	id := func(s string) history.UUID {
		u, err := history.ParseUUID(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	pin := "00000000-0000-4000-8000-000000000046"
	c := history.Content{}
	a := history.Version{Asset: id("00000000-0000-4000-8000-000000000008"), Version: id(q.First), Path: "facts.md", Sequence: 1, Revision: id("00000000-0000-4000-8000-00000000000a"), Content: &c}
	b := history.Version{Asset: id("00000000-0000-4000-8000-00000000002b"), Version: id(q.Second), Path: "facts.md", Sequence: 4, Revision: id("00000000-0000-4000-8000-000000000028"), Content: &c}
	x, y := DetailVersionOf(a), DetailVersionOf(b)
	cmp := history.CompareVersions(a, b)
	r := DetailResult{Query: q, Pin: pin, PinSequence: "7", FromVersion: &x, ToVersion: &y,
		Manifest: []DetailEntry{}, Versions: []DetailVersion{}, Changes: DetailChangesOf(cmp.Changes),
		Comparison: "not_supported", Operation: cmp.Operation}
	var out bytes.Buffer
	send := func(f Frame) error { return WriteFrame(&out, f) }
	if err := SendDetail(send, q, r, nil); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Clone(out.Bytes())
	if got, _, err := ReceiveDetail(bytes.NewReader(raw), q); err != nil || len(got.Changes) != 2 {
		t.Fatal(got, err)
	}
	if _, _, err := ReceiveDetail(bytes.NewReader(raw[:len(raw)-1]), q); err == nil {
		t.Fatal("truncated completion")
	}
	if _, _, err := ReceiveDetail(bytes.NewReader(append(raw, 0)), q); err == nil {
		t.Fatal("trailing bytes")
	}
	r.Changes = r.Changes[:1]
	if err := SendDetail(send, q, r, nil); err == nil {
		t.Fatal("incomplete comparison")
	}
}
