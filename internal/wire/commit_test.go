package wire

import (
	"bytes"
	"errors"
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

func TestCommitBindingErrorRequiresExactFrameAndEOF(t *testing.T) {
	var b bytes.Buffer
	if err := SendCommitBindingMismatch(func(f Frame) error { return WriteFrame(&b, f) }); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Clone(b.Bytes())
	for _, read := range []func([]byte) error{
		func(p []byte) error { _, err := ReadCommitNeed(bytes.NewReader(p)); return err },
		func(p []byte) error {
			_, err := ReadRecoveryEnd(bytes.NewReader(p), RecoveryRequest{Operation: "commit"})
			return err
		},
	} {
		if err := read(raw); !errors.Is(err, ErrCommitBindingMismatch) {
			t.Fatal(err)
		}
		for _, bad := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), 0), append(bytes.Clone(raw), raw...)} {
			if err := read(bad); err == nil || errors.Is(err, ErrCommitBindingMismatch) {
				t.Fatal("malformed mismatch classified", err)
			}
		}
		b.Reset()
		if err := WriteFrame(&b, Frame{Type: Error, Payload: []byte(`{"operation":"commit","status":"REQUEST_BINDING_MISMATCH","input_digest":"hidden"}`)}); err != nil {
			t.Fatal(err)
		}
		if err := read(b.Bytes()); err == nil || errors.Is(err, ErrCommitBindingMismatch) {
			t.Fatal("extra fields accepted", err)
		}
	}
}
