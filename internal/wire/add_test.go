package wire

import (
	"bytes"
	"errors"
	"testing"
)

func TestAddDiagnosticNotTerminal(t *testing.T) {
	q := AddRequest{Operation: "strand_add_v1"}
	for _, code := range []error{ErrRemoteDenied, ErrRemoteIntegrity, ErrCommitBindingMismatch} {
		var b bytes.Buffer
		if err := WriteDiagnostic(&b, q.Operation, code); err != nil {
			t.Fatal(err)
		}
		raw := append([]byte(nil), b.Bytes()...)
		if got, err := ReadAddReceipt(bytes.NewReader(raw), q); !errors.Is(err, code) || got != (AddReceipt{}) {
			t.Fatal(got, err)
		}
		if _, err := ReadAddReceipt(bytes.NewReader(append(raw, 0)), q); !errors.Is(err, ErrProtocol) {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if err := WriteDiagnostic(&b, "snapshot", ErrCommitBindingMismatch); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	if err := WriteDiagnostic(&b, "snapshot", ErrRemoteDenied); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAddReceipt(&b, q); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
}
