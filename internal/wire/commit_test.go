package wire

import (
	"bytes"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
)

func TestCommitNeedOrderedAndBounded(t *testing.T) {
	var a, b binding.Digest
	a[31], b[31] = 1, 2
	var buf bytes.Buffer
	send := func(f Frame) error { return WriteFrame(&buf, f) }
	if err := SendCommitNeed(send, []binding.Digest{a, b}); err != nil {
		t.Fatal(err)
	}
	need, err := ReadCommitNeed(&buf)
	if err != nil || len(need) != 2 || need[0] != a || need[1] != b {
		t.Fatal(need, err)
	}
	if err := SendCommitNeed(send, []binding.Digest{b, a}); err == nil {
		t.Fatal("unsorted need accepted")
	}
	if err := SendCommitNeed(send, []binding.Digest{a, a}); err == nil {
		t.Fatal("duplicate need accepted")
	}
}
