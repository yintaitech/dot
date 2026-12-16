package wire

import (
	"encoding/json"
	"errors"
	"io"
)

// A diagnostic precedes all response data. It is never a terminal outcome.
var (
	ErrRemoteDenied    = errors.New("DENIED_OR_UNAVAILABLE")
	ErrRemoteIntegrity = errors.New("INTEGRITY_ERROR")
)

func diagnosticOperation(op string) bool {
	switch op {
	case "result", "resolve", "snapshot", "init_snapshot", "incremental_snapshot", "snapshot_batch_v1", "strand_add_v1":
		return true
	}
	return false
}

func WriteDiagnostic(w io.Writer, op string, code error) error {
	if !diagnosticOperation(op) || (code != ErrRemoteDenied && code != ErrRemoteIntegrity && !(op == "strand_add_v1" && code == ErrCommitBindingMismatch)) {
		return ErrProtocol
	}
	p, err := json.Marshal(map[string]string{"operation": op, "status": code.Error()})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Error, Payload: p})
}

func readDiagnostic(r io.Reader, f Frame, expected string) error {
	if f.Type != Error || !diagnosticOperation(expected) {
		return ErrProtocol
	}
	m, err := object(f.Payload, "operation", "status")
	if err != nil {
		return ErrProtocol
	}
	op, _ := stringValue(m["operation"])
	status, _ := stringValue(m["status"])
	if op != expected || RequireEOF(r) != nil {
		return ErrProtocol
	}
	switch status {
	case ErrRemoteDenied.Error():
		return ErrRemoteDenied
	case ErrRemoteIntegrity.Error():
		return ErrRemoteIntegrity
	case ErrCommitBindingMismatch.Error():
		if expected == "strand_add_v1" {
			return ErrCommitBindingMismatch
		}
	}
	return ErrProtocol
}
