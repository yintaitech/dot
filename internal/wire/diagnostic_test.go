package wire

import (
	"bytes"
	"testing"
)

func TestDiagnosticMustMatchAndEnd(t *testing.T) {
	for _, op := range []string{"result", "resolve", "snapshot", "init_snapshot", "incremental_snapshot"} {
		for _, code := range []error{ErrRemoteDenied, ErrRemoteIntegrity} {
			var b bytes.Buffer
			if err := WriteDiagnostic(&b, op, code); err != nil {
				t.Fatal(err)
			}
			read := func(payload []byte) error {
				r := bytes.NewReader(payload)
				if op == "result" || op == "resolve" {
					e, err := ReadRecoveryEnd(r, RecoveryRequest{Operation: op})
					if e.Status != "" {
						t.Fatal("fabricated terminal")
					}
					return err
				}
				q := SnapshotRequest{Initialize: op == "init_snapshot"}
				var d SnapshotData
				var err error
				if op == "incremental_snapshot" {
					q.BaseManifest = "digest"
					d, err = ReceiveIncrementalSnapshot(r, diagnosticInput{}, q, nil)
				} else {
					d, err = ReceiveSnapshot(r, q)
				}
				if d.Contents != nil {
					t.Fatal("published snapshot")
				}
				return err
			}
			if err := read(b.Bytes()); err != code {
				t.Fatal(op, err)
			}
			if err := read(append(b.Bytes(), 0)); err != ErrProtocol {
				t.Fatal(op, "trailing", err)
			}
			for _, payload := range []string{
				`{"operation":"commit","status":"DENIED_OR_UNAVAILABLE"}`,
				`{"operation":"` + op + `","status":"INTEGRITY_ERROR","target":"hidden"}`,
				`{"operation":"` + op + `","status":"OK"}`,
			} {
				b.Reset()
				if err := WriteFrame(&b, Frame{Type: Error, Payload: []byte(payload)}); err != nil {
					t.Fatal(err)
				}
				if err := read(b.Bytes()); err != ErrProtocol {
					t.Fatal(op, payload, err)
				}
			}
		}
	}
}

type diagnosticInput struct{}

func (diagnosticInput) Write([]byte) (int, error) { panic("unexpected request after diagnostic") }
func (diagnosticInput) Close() error              { return nil }
