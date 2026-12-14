//go:build linux

package workspace

import (
	"bytes"
	"testing"
)

func TestRecordEnvelope(t *testing.T) {
	payload := []byte(`{"version":1}`)
	raw, err := encodeRecord(payload)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeRecord(raw)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatal(got, err)
	}
	for _, offset := range []int{0, 8, 40} {
		bad := bytes.Clone(raw)
		bad[offset] ^= 1
		if _, err := decodeRecord(bad); err == nil {
			t.Fatal("corrupt record accepted", offset)
		}
	}
	if _, err := decodeRecord(raw[:len(raw)-1]); err == nil {
		t.Fatal("truncated record accepted")
	}
}
