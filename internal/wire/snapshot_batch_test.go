package wire

import (
	"fmt"
	"github.com/yintaitech/dot/internal/history"
	"testing"
)

// The logical target/base budgets count bytes even where every digest is
// reused, without allocating 16 GiB or running the formal scale fixture.
func TestBatchBudgetHighReuse(t *testing.T) {
	m := BatchMember{Sequence: "1", BaseBytes: history.MaxLiveBytes}
	v := SnapshotManifest{Sequence: 1, Entries: map[string]history.Entry{}}
	for i := uint64(0); i < history.MaxLiveBytes/history.MaxAssetBytes; i++ {
		v.Entries[fmt.Sprint(i)] = history.Entry{Content: history.Content{Length: history.MaxAssetBytes}}
	}
	b := &BatchBudget{}
	if e := b.Manifest(m, v, 1024); e != nil {
		t.Fatal(e)
	}
	b.Base = history.MaxLiveBytes
	b.Count = 1
	if !b.CanNext() {
		t.Fatal("second bounded member rejected")
	}
	if e := b.Manifest(m, v, 1024); e != nil {
		t.Fatal(e)
	}
	b.Base += history.MaxLiveBytes
	b.Count++
	if b.Wire != 0 || b.Target != MaxBatchBytes || b.CanNext() {
		t.Fatal("high reuse bypassed logical bytes")
	}
	if e := b.Manifest(m, v, 1024); e == nil {
		t.Fatal("third target accepted")
	}
}
