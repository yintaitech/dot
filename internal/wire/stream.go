package wire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
)

const MaxLogicalControl = 1 << 20
const MaxSpool = 512 << 20

type StreamSpec struct {
	Kind   string
	Length uint64
	Digest string
}

func validKind(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := range s {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// ReceiveStream writes to caller-owned PRIVATE staging only. On any error
// the staging must be discarded and the session closed. A verified stream is
// not a completed operation or permission to publish. The caller supplies
// the operation-specific kind and remaining aggregate budget.
func ReceiveStream(r io.Reader, stage io.Writer, kind string, budget uint64) (StreamSpec, error) {
	if !validKind(kind) || budget > MaxSpool {
		return StreamSpec{}, ErrProtocol
	}
	f, err := ReadFrame(r)
	if err != nil {
		return StreamSpec{}, err
	}
	return receiveStreamBody(r, stage, kind, budget, f)
}

func receiveStreamBody(r io.Reader, stage io.Writer, kind string, budget uint64, f Frame) (StreamSpec, error) {
	m, err := object(f.Payload, "operation", "kind", "length", "sha256")
	if err != nil || f.Type != Control {
		return StreamSpec{}, ErrProtocol
	}
	op, _ := stringValue(m["operation"])
	k, _ := stringValue(m["kind"])
	n, ok := decimal(m["length"])
	d, _ := stringValue(m["sha256"])
	if op != "stream_begin" || k != kind || !ok || n > budget || !hexLower(d, 64) {
		return StreamSpec{}, ErrProtocol
	}
	h := sha256.New()
	remaining := n
	for remaining > 0 {
		f, err = ReadFrame(r)
		if err != nil {
			return StreamSpec{}, err
		}
		if f.Type != Bytes || uint64(len(f.Payload)) > remaining {
			return StreamSpec{}, ErrProtocol
		}
		if err = writeExact(stage, f.Payload); err != nil {
			return StreamSpec{}, err
		}
		_, _ = h.Write(f.Payload)
		remaining -= uint64(len(f.Payload))
	}
	f, err = ReadFrame(r)
	if err != nil {
		return StreamSpec{}, err
	}
	m, err = object(f.Payload, "operation")
	if err != nil || f.Type != Control {
		return StreamSpec{}, ErrProtocol
	}
	op, _ = stringValue(m["operation"])
	if op != "stream_end" || hex.EncodeToString(h.Sum(nil)) != d {
		return StreamSpec{}, ErrProtocol
	}
	return StreamSpec{Kind: k, Length: n, Digest: d}, nil
}

// SendStream does not buffer the entire source. The caller must supply
// previously verified immutable staged bytes and a per-frame admission
// writer when sending protected output. A mismatch aborts the session;
// no stream_end is emitted. The caller enforces the aggregate quota.
func SendStream(send func(Frame) error, source io.Reader, spec StreamSpec) error {
	if !validKind(spec.Kind) || spec.Length > MaxSpool || !hexLower(spec.Digest, 64) {
		return ErrProtocol
	}
	p, err := json.Marshal(struct {
		Operation string `json:"operation"`
		Kind      string `json:"kind"`
		Length    string `json:"length"`
		SHA256    string `json:"sha256"`
	}{"stream_begin", spec.Kind, strconv.FormatUint(spec.Length, 10), spec.Digest})
	if err != nil {
		return err
	}
	if err = send(Frame{Type: Control, Payload: p}); err != nil {
		return err
	}
	buf := make([]byte, MaxPayload)
	h := sha256.New()
	for remaining := spec.Length; remaining > 0; {
		n := min(remaining, uint64(len(buf)))
		if _, err = io.ReadFull(source, buf[:int(n)]); err != nil {
			return err
		}
		_, _ = h.Write(buf[:int(n)])
		if err = send(Frame{Type: Bytes, Payload: buf[:int(n)]}); err != nil {
			return err
		}
		remaining -= n
	}
	if err = RequireEOF(source); err != nil || hex.EncodeToString(h.Sum(nil)) != spec.Digest {
		return ErrProtocol
	}
	return send(Frame{Type: Control, Payload: []byte(`{"operation":"stream_end"}`)})
}

// RequireEOF is called after the operation-specific END has been fully
// validated, not instead of validating END. Even one trailing byte fails.
func RequireEOF(r io.Reader) error {
	var b [1]byte
	n, err := io.ReadFull(r, b[:])
	if n == 0 && err == io.EOF {
		return nil
	}
	return ErrProtocol
}
